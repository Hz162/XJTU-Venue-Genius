package venue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const metadataFreshFor = 15 * time.Minute
const metadataRetryAfter = 5 * time.Minute

type metadataEntry struct {
	VenueID   int       `json:"venueId"`
	VenueName string    `json:"venueName"`
	Limit     int       `json:"limit"`
	UpdatedAt time.Time `json:"updatedAt"`
	SourceURL string    `json:"sourceUrl,omitempty"`
	live      bool
}
type metadataFile struct {
	Version       int             `json:"version"`
	Origin        string          `json:"origin"`
	NextRefresh   time.Time       `json:"nextRefresh"`
	Entries       []metadataEntry `json:"entries"`
	ObservedNames map[int]string  `json:"observedNames,omitempty"`
}
type catalogueFlight struct {
	done   chan struct{}
	epoch  int64
	venues []Venue
	err    error
}

func (c *Client) EnableMetadataCache(dir string) error {
	c.bookingLimitsMu.Lock()
	defer c.bookingLimitsMu.Unlock()
	c.metadataPath = filepath.Join(dir, "venue-metadata.json")
	raw, err := os.ReadFile(c.metadataPath)
	if errors.Is(err, os.ErrNotExist) {
		return c.seedMetadataSnapshotLocked(time.Now())
	}
	if err != nil {
		return err
	}
	var file metadataFile
	if err = json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("读取场馆缓存失败: %w", err)
	}
	if file.Version != 1 || file.Origin != c.rootURL {
		return fmt.Errorf("场馆缓存版本或来源不匹配")
	}
	entries := make(map[int]metadataEntry)
	now := time.Now()
	for _, entry := range file.Entries {
		if !validMetadataEntry(entry, now) {
			continue
		}
		entries[entry.VenueID] = entry
	}
	c.metadata = entries
	c.metadataNames = make(map[int]string)
	for id, name := range file.ObservedNames {
		if id > 0 && strings.TrimSpace(name) != "" {
			c.metadataNames[id] = name
		}
	}
	if file.NextRefresh.After(now) && file.NextRefresh.Before(now.Add(metadataFreshFor)) {
		c.metadataNextRefresh = file.NextRefresh
	}
	return c.seedMetadataSnapshotLocked(now)
}

func validMetadataEntry(entry metadataEntry, now time.Time) bool {
	return entry.VenueID > 0 && entry.Limit > 0 && strings.TrimSpace(entry.VenueName) != "" &&
		!entry.UpdatedAt.IsZero() && !entry.UpdatedAt.After(now)
}

func (c *Client) persistMetadataLocked() error {
	if c.metadataPath == "" {
		return nil
	}
	file := metadataFile{Version: 1, Origin: c.rootURL, NextRefresh: c.metadataNextRefresh, ObservedNames: c.metadataNames}
	for _, entry := range c.metadata {
		file.Entries = append(file.Entries, entry)
	}
	sort.Slice(file.Entries, func(i, j int) bool { return file.Entries[i].VenueID < file.Entries[j].VenueID })
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(c.metadataPath), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.metadataPath), ".venue-metadata-*.tmp")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp, c.metadataPath)
}

func (c *Client) SetMetadataRefreshAllowed(allowed func() bool) {
	c.bookingLimitsMu.Lock()
	c.metadataAllowed = allowed
	c.bookingLimitsMu.Unlock()
}
func (c *Client) mayRefreshMetadata() bool {
	c.bookingLimitsMu.RLock()
	allowed := c.metadataAllowed
	c.bookingLimitsMu.RUnlock()
	return allowed == nil || allowed()
}

// The client coalesces catalogue reads and owns the persistent successful cache.
// Normal browsing uses FetchVenues; optional maintenance obeys freshness/backoff.
func (c *Client) RefreshMetadataIfDue(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.mayRefreshMetadata() {
		return nil
	}
	c.bookingLimitsMu.RLock()
	due := !time.Now().Before(c.metadataNextRefresh)
	c.bookingLimitsMu.RUnlock()
	if !due {
		return nil
	}
	_, err := c.FetchVenues(ctx)
	return err
}

func (c *Client) mergeMetadataLocked(venues []Venue, now time.Time) {
	if c.metadata == nil {
		c.metadata = make(map[int]metadataEntry)
	}
	if c.metadataNames == nil {
		c.metadataNames = make(map[int]string)
	}
	for id, entry := range c.metadata {
		entry.live = false
		c.metadata[id] = entry
	}
	valid := false
	for _, v := range venues {
		if strings.TrimSpace(v.Name) != "" {
			c.metadataNames[v.ID] = v.Name
		}
		if v.AdvanceNum > 0 && strings.TrimSpace(v.Name) != "" {
			c.metadata[v.ID] = metadataEntry{
				VenueID: v.ID, VenueName: v.Name, Limit: v.AdvanceNum, UpdatedAt: now,
				SourceURL: c.baseURL + "/product/productData.html", live: true,
			}
			valid = true
		}
	}
	if valid {
		c.metadataNextRefresh = now.Add(metadataFreshFor)
	} else {
		c.metadataNextRefresh = now.Add(metadataRetryAfter)
	}
	if err := c.persistMetadataLocked(); err != nil {
		log.Printf("[venue-metadata] cache save failed: %v", err)
	}
}
