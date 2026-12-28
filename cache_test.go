package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"go.etcd.io/bbolt"
)

// The bucket is what stops one key's answers being served to another's.
//
// Which fields an answer carries is decided by the plan behind the key, so a
// cache keyed on the address alone hands a max-tier caller a free-tier answer,
// which reads as "not flagged" rather than "not included". That is the exact
// trap this product's absent-versus-false design exists to prevent, and the
// reference CLI this one follows has it.
func TestCacheBucketSeparatesCredentials(t *testing.T) {
	const host = "https://api.vpndetection.io"

	free := cacheBucket("key-free", host)
	max := cacheBucket("key-max", host)
	if free == max {
		t.Fatalf("two keys share a bucket: %q", free)
	}

	// Same key, same bucket, or the cache never hits.
	if cacheBucket("key-free", host) != free {
		t.Error("the bucket is not stable for one key")
	}

	// Different API, different bucket: two deployments answer differently for
	// the same address under the same key.
	if cacheBucket("key-free", "https://api.example.com") == free {
		t.Error("two deployments share a bucket")
	}

	// An unauthenticated run has its own bucket rather than borrowing one.
	if cacheBucket("", host) == free {
		t.Error("unauthenticated shares a bucket with a key")
	}

	// The key must not be recoverable from the bucket name, which is written to
	// disk in the clear.
	for _, b := range []string{free, max} {
		if strings.Contains(b, "key-free") || strings.Contains(b, "key-max") {
			t.Errorf("the bucket name leaks the key: %q", b)
		}
	}
}

// The host is what distinguishes deployments, so the bucket has to survive a
// base URL given with a path or a trailing slash.
func TestCacheBucketNormalizesBaseURL(t *testing.T) {
	a := cacheBucket("k", "https://api.example.com")
	b := cacheBucket("k", "https://api.example.com/")
	if a != b {
		t.Errorf("a trailing slash changed the bucket: %q vs %q", a, b)
	}
	if cacheBucket("k", "") == cacheBucket("k", "https://api.example.com") {
		t.Error("the default and another deployment share a bucket")
	}
}

// The partition has to hold where the cache is used, not only in cacheBucket: a
// NewClient that opened it under an empty key shares one bucket across every key,
// and one that dropped the base URL shares it across every deployment.
func TestCacheServesAnAnswerOnlyToTheKeyAndHostThatFetchedIt(t *testing.T) {
	isolateConfig(t)
	t.Setenv("VPNDETECTION_BASE_URL", "")
	savedConfig, savedKey, savedBaseURL := gConfig, fKey, fBaseURL
	t.Cleanup(func() { gConfig, fKey, fBaseURL = savedConfig, savedKey, savedBaseURL })
	gConfig = NewConfig()

	open := func(key, baseURL string) *Client {
		t.Helper()
		fKey, fBaseURL = key, baseURL
		client, err := NewClient()
		if err != nil {
			t.Fatal(err)
		}
		if client.cache == nil {
			t.Fatal("the cache did not open")
		}
		return client
	}

	const ip = "45.83.91.1"
	hosting := true

	maxTier := open("key-max", "")
	answer := &vpndetection.Result{LookupResponse: vpndetection.LookupResponse{IP: ip, IsHosting: &hosting}}
	maxTier.cache.PutBatch(map[string]Answer{ip: {Result: answer}}, "")
	maxTier.Close()

	freeTier := open("key-free", "")
	leaked := freeTier.cache.Get(ip, "")
	freeTier.Close()
	if leaked != nil {
		t.Error("the free key was served the max key's cached answer")
	}

	elsewhere := open("key-max", "https://api.example.com")
	leaked = elsewhere.cache.Get(ip, "")
	elsewhere.Close()
	if leaked != nil {
		t.Error("another deployment was served the default one's cached answer")
	}

	again := open("key-max", "")
	hit := again.cache.Get(ip, "")
	again.Close()
	if hit == nil || hit.Result.IsHosting == nil {
		t.Error("the max key does not get its own cached answer back")
	}
}

// An answer past its TTL is not served: a plan changed or an address moved
// since it was fetched, and the next lookup asks again.
func TestCacheForgetsAnExpiredAnswer(t *testing.T) {
	isolateConfig(t)
	const ip = "45.83.91.1"
	answer := map[string]Answer{ip: {Result: &vpndetection.Result{LookupResponse: vpndetection.LookupResponse{
		IP: ip,
	}}}}

	fresh, err := OpenCache("k", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fresh.PutBatch(answer, "")
	hit := fresh.Get(ip, "")
	_ = fresh.Close()
	if hit == nil {
		t.Fatal("an answer within its TTL was not served")
	}

	stale, err := OpenCache("k", "", time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Close()
	time.Sleep(time.Millisecond)
	if stale.Get(ip, "") != nil {
		t.Error("an answer past its TTL was served")
	}
}

// An answer cut to the basics past its organization's lookups with every field
// is not cached, so the lookup after a reset, a subscription or a raised cap asks
// again and gets every field.
func TestCacheSkipsACappedAnswer(t *testing.T) {
	isolateConfig(t)
	yes, no := true, false
	answers := []struct {
		ip         string
		capReached *bool
		cached     bool
	}{
		{"45.83.91.2", &yes, false},
		{"45.83.91.4", &no, true},
		{"45.83.91.5", nil, true},
	}

	cache, err := OpenCache("k", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	batch := make(map[string]Answer, len(answers))
	for _, a := range answers {
		batch[a.ip] = Answer{Result: &vpndetection.Result{LookupResponse: vpndetection.LookupResponse{
			IP: a.ip, CapReached: a.capReached,
		}}}
	}
	cache.PutBatch(batch, "")
	for _, a := range answers {
		if got := cache.Get(a.ip, "") != nil; got != a.cached {
			t.Errorf("%s: cached is %v, want %v", a.ip, got, a.cached)
		}
	}
}

// An answer to a lookup that sent a visitor's agent carries that agent's verdict,
// so the cache serves it to that agent's lookups alone: never to another agent's,
// nor to one sending none, which is never served an agent's answer either.
func TestCacheServesAnAnswerOnlyToTheAgentItWasFetchedFor(t *testing.T) {
	var requests atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		answer := map[string]any{"ip": strings.TrimPrefix(r.URL.Path, "/"), "is_vpn": false}
		if agent := r.URL.Query().Get("user_agent"); agent != "" {
			answer["user_agent"] = map[string]any{"agent": agent, "kind": "bot", "verdict": "spoofed"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(api.Close)

	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")
	savedConfig, savedBaseURL, savedNoCache := gConfig, fBaseURL, fNoCache
	t.Cleanup(func() { gConfig, fBaseURL, fNoCache = savedConfig, savedBaseURL, savedNoCache })
	gConfig, fBaseURL, fNoCache = NewConfig(), api.URL, false

	const ip = "45.83.91.1"
	steps := []struct {
		agent   string
		fetched bool
	}{
		{"Googlebot", true}, {"Googlebot", false}, {"bingbot", true},
		{"", true}, {"", false}, {"Googlebot", false}, {"bingbot", false},
	}
	for i, step := range steps {
		client, err := NewClient()
		if err != nil {
			t.Fatal(err)
		}
		if client.cache == nil {
			t.Fatal("the cache did not open")
		}
		before := requests.Load()
		answers, err := client.LookupBatch(t.Context(), []string{ip}, step.agent)
		client.Close()
		if err != nil {
			t.Fatal(err)
		}
		if fetched := requests.Load() > before; fetched != step.fetched {
			t.Errorf("step %d, agent %q: fetched is %v, want %v", i, step.agent, fetched, step.fetched)
		}
		answer := answers[ip]
		if answer.Err != nil || answer.Result == nil {
			t.Fatalf("step %d: unanswered: %v", i, answer.Err)
		}
		got := ""
		if answer.Result.UserAgent != nil {
			got = answer.Result.UserAgent.Agent
		}
		if got != step.agent {
			t.Errorf("step %d: a lookup sending agent %q was served the verdict on %q", i, step.agent, got)
		}
	}
}

// An entry written before 2.0.0 holds a left-out is_vpn as false and a left-out
// asn.type as "", and one before 2.5.0 a proxy object without its match. This
// version would print each as the plan's answer, so each is a miss.
func TestCacheMissesAnEntryOfAnOlderFormat(t *testing.T) {
	isolateConfig(t)
	cache, err := OpenCache("k", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	for before, rest := range map[string]string{
		"2.0.0": `"r":{"ip":"45.83.91.1","is_vpn":false,"asn":{"asn":9009,"type":""}},"u":["asn.type"]}`,
		"2.5.0": `"r":{"ip":"45.83.91.1","is_resproxy":true,"resproxy":{"provider":"p","hits":3}},"v":2}`,
	} {
		old := fmt.Sprintf(`{"c":%q,%s`, time.Now().Format(time.RFC3339Nano), rest)
		if err := cache.db.Update(func(tx *bbolt.Tx) error {
			return tx.Bucket(cache.bucket).Put([]byte("45.83.91.1"), []byte(old))
		}); err != nil {
			t.Fatal(err)
		}
		if hit := cache.Get("45.83.91.1", ""); hit != nil {
			t.Errorf("served an entry written before %s: %+v", before, hit.Result)
		}
	}
	cache.PutBatch(map[string]Answer{"45.83.91.2": {Result: &vpndetection.Result{
		LookupResponse: vpndetection.LookupResponse{IP: "45.83.91.2"},
	}}}, "")
	if cache.Get("45.83.91.2", "") == nil {
		t.Error("missed an entry this version wrote")
	}
}
