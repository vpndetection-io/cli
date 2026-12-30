package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"golang.org/x/sync/errgroup"
)

// Client is the SDK client plus this CLI's own disk cache.
//
// The SDK has no cache interface to plug into, so the read-through lives here
// and the SDK's in-memory cache is switched OFF: it would be a second copy of
// every answer for the length of one short-lived process, and on a `bulk` over
// a large range that copy is the thing that decides whether the command fits in
// memory.
type Client struct {
	api   *vpndetection.Client
	cache *Cache
	key   string
	// spent is the refusal of a spent quota, which answers every later lookup unsent.
	spent atomic.Pointer[vpndetection.Error]
}

// NewClient builds the client the current invocation should use.
func NewClient() (*Client, error) {
	if err := gConfig.checkNamedSession(); err != nil {
		return nil, err
	}
	key, _ := gConfig.ResolveKey()

	opts := []vpndetection.Option{
		vpndetection.WithHTTPClient(namedHTTPClient()),
		vpndetection.WithoutCache(),
		vpndetection.WithConcurrency(resolveConcurrency()),
		vpndetection.WithRetries(resolveRetries()),
	}
	if key != "" {
		opts = append(opts, vpndetection.WithAPIKey(key))
	}
	baseURL := gConfig.ResolveBaseURL()
	// --key lets an unknown --session through, and a misspelled one would send the key elsewhere without a word.
	if fSession != "" && fBaseURL == "" && gConfig.Sessions[fSession] == nil {
		fmt.Fprintf(os.Stderr, "warn: no session named %q, so the key goes to %s\n",
			fSession, withoutLogin(authBaseURL(baseURL)))
	}
	if baseURL != "" {
		opts = append(opts, vpndetection.WithBaseURL(baseURL))
	}

	api, err := vpndetection.New(opts...)
	if err != nil {
		return nil, err
	}
	touchSession(key)

	c := &Client{api: api, key: key}
	if gConfig.CacheEnabled && !fNoCache {
		cache, err := OpenCache(key, baseURL, gConfig.cacheTTL())
		if err != nil {
			// Not fatal: a cache is an optimization, and a locked database in
			// another terminal should slow this run down rather than stop it.
			fmt.Fprintf(os.Stderr, "warn: cache unavailable, continuing without it: %v\n", err)
		} else {
			c.cache = cache
		}
	}
	return c, nil
}

// namedHTTPClient is the SDK's own default, a 30 second timeout, on a transport
// that names this CLI on every request ahead of the SDK.
func namedHTTPClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: agentTransport{next: http.DefaultTransport}}
}

// agentTransport puts vpndetection-cli/<version> first in the User-Agent the
// SDK has already set, vpndetection-go/<version>.
type agentTransport struct {
	next http.RoundTripper
}

func (t agentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A RoundTripper must not modify the request it is given.
	named := req.Clone(req.Context())
	agent := "vpndetection-cli/" + version
	if sdk := req.Header.Get("User-Agent"); sdk != "" {
		agent += " " + sdk
	}
	named.Header.Set("User-Agent", agent)
	return t.next.RoundTrip(named)
}

// Close releases the cache.
func (c *Client) Close() {
	_ = c.cache.Close()
}

// HasKey reports whether this invocation is authenticated.
func (c *Client) HasKey() bool { return c.key != "" }

// Answer is one address's lookup: the SDK's answer, the error that stands in
// for it, or both for a capped answer (capped).
type Answer struct {
	Result *vpndetection.Result
	Err    error
	// Cached says it came from the disk cache, so an earlier plan may be behind it.
	Cached bool
}

// capped is the answer a capped lookup raised quota_exceeded for, or nil. The
// SDK raises an answer with cap_reached true with the answer as the error's
// Result: printed as any answer, it still fails the command. The API refuses a
// lookup past its organization's quota instead since 2026-12-04, an error with
// no Result, so this holds only for an answer an older API served.
func capped(err error) *vpndetection.Result {
	var apiErr *vpndetection.Error
	if errors.As(err, &apiErr) && apiErr.Kind == vpndetection.KindQuotaExceeded {
		return apiErr.Result
	}
	return nil
}

// LookupBatch classifies many addresses, serving what it can from cache and
// asking only for the rest.
//
// The SDK's batch keeps its own semantics - answers keyed by address,
// duplicates collapsed, a failing address carrying its error rather than
// failing the batch - so nothing here re-implements concurrency. POST /batch
// needs a paid plan, so without a key each address is its own lookup
// (lookupEach), and so is each one a batch was refused for, which is what a key
// on the free plan gets for more than one address.
//
// A non-empty agent is a visitor's User-Agent, sent with every address, and an
// answer is cached for that agent alone.
//
// A bogon is answered by the SDK without a request and is not cached: it costs
// nothing to recompute and would otherwise take a slot.
func (c *Client) LookupBatch(
	ctx context.Context, ips []string, agent string,
) (map[string]Answer, error) {
	out := make(map[string]Answer, len(ips))
	miss := make([]string, 0, len(ips))
	for _, ip := range ips {
		if _, done := out[ip]; done {
			continue
		}
		if c.api.IsBogon(ip) {
			miss = append(miss, ip)
			continue
		}
		if hit := c.cache.Get(ip, agent); hit != nil {
			out[ip] = *hit
			continue
		}
		miss = append(miss, ip)
	}

	if len(miss) == 0 {
		return out, nil
	}

	var answers map[string]vpndetection.BatchResult
	if c.HasKey() {
		var err error
		if answers, err = c.api.LookupBatch(ctx, miss, vpndetection.UserAgent(agent)); err != nil {
			return out, err
		}
		if refused := needPaid(miss, answers); len(refused) > 0 {
			maps.Copy(answers, c.lookupEach(ctx, refused, agent))
		}
	} else {
		answers = c.lookupEach(ctx, miss, agent)
	}
	fresh := make(map[string]Answer, len(answers))
	for ip, answer := range answers {
		out[ip] = Answer{Result: answer.Result, Err: answer.Err}
		if r := capped(answer.Err); r != nil {
			out[ip] = Answer{Result: r, Err: answer.Err}
		}
		// Errors are never cached: a 429 or a dropped connection is a fact
		// about this moment, and caching it would make the next run report a
		// failure that is no longer happening. Nor is a capped answer.
		if answer.Err == nil && answer.Result != nil && !answer.Result.IsBogon {
			fresh[ip] = out[ip]
		}
	}
	c.cache.PutBatch(fresh, agent)
	return out, nil
}

// lookupEach answers addresses one GET each, at the batch width, for a caller
// whose batch is refused: no key, or a key on the free plan. A 429 with
// Retry-After is the free rate, which the SDK waits out and retries; one without
// is a spent quota, which it never retries, and which answers every address
// after it without a request. A capped answer spends
// nothing: the next address's answer still has the basics.
func (c *Client) lookupEach(
	ctx context.Context, ips []string, agent string,
) map[string]vpndetection.BatchResult {
	answers := make([]vpndetection.BatchResult, len(ips))
	group := new(errgroup.Group)
	group.SetLimit(resolveConcurrency())
	for i, ip := range ips {
		group.Go(func() error {
			if spent := c.spent.Load(); spent != nil {
				answers[i] = vpndetection.BatchResult{Err: spent}
				return nil
			}
			r, err := c.api.Lookup(ctx, ip, vpndetection.UserAgent(agent))
			var apiErr *vpndetection.Error
			if errors.As(err, &apiErr) && apiErr.Kind == vpndetection.KindQuotaExceeded && apiErr.Result == nil {
				c.spent.Store(apiErr)
			}
			answers[i] = vpndetection.BatchResult{Result: r, Err: err}
			return nil
		})
	}
	// Each lookup records its own outcome and returns nil, so this only waits.
	_ = group.Wait()
	out := make(map[string]vpndetection.BatchResult, len(ips))
	for i, ip := range ips {
		out[ip] = answers[i]
	}
	return out
}

// needPaid is the addresses a batch was refused for as a paid plan's, each
// carrying the API's 402. Judged one by one, since the rest of a refused list
// can still have answers: a bogon's, which the SDK gives itself, and the last
// address of 1,001, a request of its own that the free plan answers.
func needPaid(ips []string, answers map[string]vpndetection.BatchResult) []string {
	var refused []string
	for _, ip := range ips {
		var apiErr *vpndetection.Error
		if errors.As(answers[ip].Err, &apiErr) && apiErr.StatusCode == http.StatusPaymentRequired {
			refused = append(refused, ip)
		}
	}
	return refused
}

// Database is the licensed-dataset half of the API.
func (c *Client) Database() *vpndetection.DatabaseAPI { return c.api.Database }

// requireKey refuses a command that cannot work unauthenticated, naming how to
// fix it rather than reporting a 401 from three layers down.
func (c *Client) requireKey(what string) error {
	if c.HasKey() {
		return nil
	}
	return fmt.Errorf(
		"%s needs an API key; run `%s login`, or pass --key, or set VPNDETECTION_API_KEY",
		what, progBase,
	)
}

// resolveConcurrency is the batch width: flag, then config, then the SDK's own
// default.
func resolveConcurrency() int {
	if fConcurrency > 0 {
		return fConcurrency
	}
	if gConfig.Concurrency > 0 {
		return gConfig.Concurrency
	}
	return defaultConcurrency
}

// resolveRetries is how many times a retryable failure is retried.
func resolveRetries() int {
	if fRetries >= 0 {
		return fRetries
	}
	if gConfig.Retries >= 0 {
		return gConfig.Retries
	}
	return defaultRetries
}

// explain turns an SDK error into something worth reading at a terminal.
//
// The SDK's own message is accurate and says nothing about what to DO, which
// for the two authentication failures is the entire question. A 403 gets no
// hint: it refuses a valid key for an address its allowed addresses leave out,
// a missing ip.lookup scope or plain HTTP, and the API's message names which.
func explain(err error) error {
	var apiErr *vpndetection.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.Kind {
	case vpndetection.KindUnauthorized:
		return fmt.Errorf("%w\nthe API key was not accepted; check `%s whoami`", err, progBase)
	case vpndetection.KindQuotaExceeded:
		if key, _ := gConfig.ResolveKey(); key == "" {
			return fmt.Errorf("%w\n`%s signup` creates a free account and signs this machine in", err, progBase)
		}
		return fmt.Errorf("%w\nsee `%s whoami` for the quota and when it resets", err, progBase)
	case vpndetection.KindRateLimited:
		return fmt.Errorf("%w\nslow down, or lower --concurrency", err)
	}
	return err
}

// explainDatabase is explain for the database calls, whose refusals mean other
// things. A 401 there is also what a key good for lookups gets without the
// db.download scope. A 403 is a license the organization does not hold or whose
// term has ended, an address the key's allowed addresses leave out, or a key
// sent over plain HTTP, and only its code tells them apart. The last,
// KEY_OVER_HTTP, names its own remedy.
func explainDatabase(err error) error {
	var apiErr *vpndetection.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch {
	case apiErr.Kind == vpndetection.KindUnauthorized:
		return fmt.Errorf("%w\nthe API key was not accepted, or it lacks the Download databases permission "+
			"(db.download); `%s whoami` checks the key, and the console's API keys page shows the permission",
			err, progBase)
	case apiErr.Message == "IP_NOT_ALLOWED":
		return fmt.Errorf("%w\nthe key is fine; its allowed addresses, or its organization's, leave this one out",
			err)
	case apiErr.Message == "NOT_LICENSED", apiErr.Message == "LICENSE_EXPIRED":
		return fmt.Errorf("%w\nthis organization's license does not cover that; `%s db list` shows what it holds",
			err, progBase)
	}
	return explain(err)
}
