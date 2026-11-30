package library

import (
	"os"
	"sync"
	"time"
)

const (
	browseLinkCacheFolders = 24
	browseLinkCacheBytes   = 64 << 10
	browseLinkStableAge    = 2 * time.Second
	browseLinkCacheAge     = 5 * time.Second
)

type browseLinkCacheEntry struct {
	directory os.FileInfo
	names     []string
	storedAt  time.Time
}

type browseLinkCache struct {
	mu      sync.Mutex
	entries map[[2]string]browseLinkCacheEntry
	epoch   uint64
}

func (c *browseLinkCache) lookup(key [2]string, directory os.FileInfo) ([]string, uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	saved, found := c.entries[key]
	if !found {
		return nil, c.epoch, false
	}
	now := time.Now()
	stamp := directory.ModTime()
	if !os.SameFile(directory, saved.directory) || !stamp.Equal(saved.directory.ModTime()) ||
		!stableBrowseDirectoryStamp(stamp, now) || now.Sub(saved.storedAt) > browseLinkCacheAge {
		delete(c.entries, key)
		return nil, c.epoch, false
	}
	return saved.names, c.epoch, true
}

func (c *browseLinkCache) remember(key [2]string, before, after os.FileInfo, names []string, epoch uint64) {
	now := time.Now()
	stamp := before.ModTime()
	if !os.SameFile(before, after) || !stamp.Equal(after.ModTime()) || !stableBrowseDirectoryStamp(stamp, now) {
		return
	}
	budget := 0
	for _, name := range names {
		budget += len(name) + 16
		if budget > browseLinkCacheBytes {
			return
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != c.epoch {
		return
	}
	if c.entries == nil {
		c.entries = make(map[[2]string]browseLinkCacheEntry)
	}
	if len(c.entries) >= browseLinkCacheFolders {
		oldestKey, oldestTime := key, now
		for candidate, entry := range c.entries {
			if entry.storedAt.Before(oldestTime) {
				oldestKey, oldestTime = candidate, entry.storedAt
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = browseLinkCacheEntry{directory: after, names: names, storedAt: now}
}

func stableBrowseDirectoryStamp(stamp, now time.Time) bool {
	return !stamp.IsZero() && now.Sub(stamp) > browseLinkStableAge
}

func (c *browseLinkCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.epoch++
}

func (c *browseLinkCache) invalidate(scope MountedPathKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for key := range c.entries {
		if (MountedPathKey{RootID: key[0], Relative: key[1]}).Within(scope) {
			delete(c.entries, key)
		}
	}
}
