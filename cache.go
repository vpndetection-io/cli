package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"go.etcd.io/bbolt"
)

// Cache is the on-disk lookup cache.
//
// It exists because a CLI process is short-lived: the SDK's own cache helps
// within one `bulk` run and is gone by the next command, so without this
// looking up the same address twice costs two requests and two units of quota.
//
// Entries are bucketed by CREDENTIAL, not just by address. Which fields an
// answer carries is decided by the plan behind the key, so one bucket shared
// across keys hands a max-tier caller a free-tier answer it would read as "not
// flagged" - the absent-versus-false trap, served from our own disk. The bucket
// name is a hash of the key plus the API host; the key itself never lands on
// disk here. Within it an answer is stored under its address and the visitor's
// agent sent with it, if any, since that answer carries the agent's verdict.
type Cache struct {
	db     *bbolt.DB
	bucket []byte
	ttl    time.Duration
}

// entry is one cached answer.
type entry struct {
	// Created is when it was fetched, for the TTL.
	Created time.Time `json:"c"`
	// Result is the answer exactly as the SDK returned it.
	Result *vpndetection.Result `json:"r"`
	// Format is entryFormat for an entry this version can read.
	Format int `json:"v,omitempty"`
}

// entryFormat marks an entry this version reads as the API answered it; any
// other is a miss. Before 2, written from 2.0.0, a left-out is_vpn was kept as
// false and a left-out asn.type as "". Before 3, from 2.5.0, a proxy object was
// kept without its match, which would read as the plan leaving it out.
const entryFormat = 3

// CachePath is the cache database file.
func CachePath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "cache.boltdb"), nil
}

// OpenCache opens the cache for one credential.
//
// A failure to open is NOT fatal to the caller: a cache is an optimization, and
// a locked or corrupt database should slow a lookup down rather than stop it.
// Callers take a nil *Cache and carry on.
func OpenCache(key, baseURL string, ttl time.Duration) (*Cache, error) {
	path, err := CachePath()
	if err != nil {
		return nil, err
	}
	// Timeout rather than block: bbolt takes an exclusive flock, so a long
	// `bulk` in another terminal would otherwise hang this one indefinitely.
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	bucket := []byte(cacheBucket(key, baseURL))
	if err := db.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucket)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Cache{db: db, bucket: bucket, ttl: ttl}, nil
}

// cacheBucket names the partition an answer for this credential belongs in.
func cacheBucket(key, baseURL string) string {
	host := "api.vpndetection.io"
	if baseURL != "" {
		if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
			host = u.Host
		} else {
			host = baseURL
		}
	}
	return keyFingerprint(key) + "|" + host
}

// Close releases the database.
func (c *Cache) Close() error {
	if c == nil {
		return nil
	}
	return c.db.Close()
}

// Get returns a cached answer to a lookup of ip sending agent, or nil when there
// is none or it has expired.
func (c *Cache) Get(ip, agent string) *Answer {
	if c == nil {
		return nil
	}
	var found *entry
	_ = c.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket(c.bucket)
		if b == nil {
			return nil
		}
		raw := b.Get(entryKey(ip, agent))
		if raw == nil {
			return nil
		}
		var e entry
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil
		}
		found = &e
		return nil
	})
	if found == nil || found.Result == nil || found.Format != entryFormat {
		return nil
	}
	if time.Since(found.Created) > c.ttl {
		// Left in place rather than deleted: expiry is read-mostly, and taking
		// a write transaction on every stale read would serialize a bulk run
		// behind the one lock bbolt has. Sweep handles removal.
		return nil
	}
	return &Answer{Result: found.Result, Cached: true}
}

// PutBatch stores many answers to lookups sending agent in one transaction,
// skipping a reduced one.
//
// Errors are swallowed by design. A full disk or a read-only home directory
// should not fail a lookup that already succeeded.
//
// bbolt starts a new mmap-backed write transaction per Update, so a bulk run
// doing one per address is dominated by transaction overhead rather than by the
// writes.
func (c *Cache) PutBatch(results map[string]Answer, agent string) {
	if c == nil || len(results) == 0 {
		return
	}
	now := time.Now()
	_ = c.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket(c.bucket)
		if b == nil {
			return nil
		}
		for ip, answer := range results {
			if answer.Result == nil || reduced(answer.Result) {
				continue
			}
			raw, err := json.Marshal(entry{Created: now, Result: answer.Result, Format: entryFormat})
			if err != nil {
				continue
			}
			if err := b.Put(entryKey(ip, agent), raw); err != nil {
				return err
			}
		}
		return nil
	})
}

// entryKey is where an answer is stored in its credential's bucket: its address,
// and with a visitor's agent a hash of that agent too. An answer to a lookup that
// sent one carries that agent's verdict, which another agent's lookup, or one
// sending none, must not be served. Hashed, because an agent can be any length.
func entryKey(ip, agent string) []byte {
	if agent == "" {
		return []byte(ip)
	}
	sum := sha256.Sum256([]byte(agent))
	return []byte(ip + "|" + hex.EncodeToString(sum[:8]))
}

// reduced reports an answer cut to the basics past its organization's lookups
// with every field. It is unbilled, so caching it saves nothing, and a cached one
// would outlive the day's reset, a new subscription or a raised cap.
func reduced(r *vpndetection.Result) bool {
	return vpndetection.BoolValue(r.CapReached)
}

// CacheStats is what `cache info` reports.
type CacheStats struct {
	Path    string
	Size    int64
	Buckets int
	Entries int
	Expired int
}

// InspectCache reports on the whole cache, across every credential.
func InspectCache(ttl time.Duration) (*CacheStats, error) {
	path, err := CachePath()
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return &CacheStats{Path: path}, nil
	}
	if err != nil {
		return nil, err
	}
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: 2 * time.Second, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer db.Close()

	stats := &CacheStats{Path: path, Size: st.Size()}
	err = db.View(func(tx *bbolt.Tx) error {
		return tx.ForEach(func(_ []byte, b *bbolt.Bucket) error {
			stats.Buckets++
			return b.ForEach(func(_, v []byte) error {
				stats.Entries++
				var e entry
				if err := json.Unmarshal(v, &e); err == nil && time.Since(e.Created) > ttl {
					stats.Expired++
				}
				return nil
			})
		})
	})
	if err != nil {
		return nil, err
	}
	return stats, nil
}

// ClearCache deletes the whole cache, every credential's entries with it.
func ClearCache() error {
	path, err := CachePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("could not clear the cache: %w", err)
	}
	return nil
}
