package venue

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// The bundled API observation seeds installations without a local cache. It is
// never treated as a response from this session or as a freshness deadline.
//
//go:embed catalogue_snapshot.json
var bundledMetadataSnapshot []byte

func loadMetadataSnapshot(raw []byte, origin string, now time.Time) ([]metadataEntry, error) {
	var snapshot struct {
		ObservedAt time.Time         `json:"observedAt"`
		Source     string            `json:"source"`
		Status     int               `json:"status"`
		Rows       []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("读取内置场馆快照失败: %w", err)
	}
	source, err := url.Parse(snapshot.Source)
	if err != nil {
		return nil, err
	}
	if source.Scheme+"://"+source.Host != origin {
		return nil, nil
	}
	if (source.Scheme != "http" && source.Scheme != "https") || source.User != nil ||
		source.Path != "/web/product/productData.html" || source.Fragment != "" ||
		snapshot.Status != http.StatusOK || snapshot.ObservedAt.IsZero() || snapshot.ObservedAt.After(now) {
		return nil, fmt.Errorf("内置场馆快照的来源、响应状态或观测时间无效")
	}
	entries := make([]metadataEntry, 0, len(snapshot.Rows))
	for _, rawRow := range snapshot.Rows {
		var row map[string]any
		if err := json.Unmarshal(rawRow, &row); err != nil {
			continue
		}
		name, _ := row["name"].(string)
		entry := metadataEntry{
			VenueID: positiveBookingLimit(row["id"]), VenueName: name,
			Limit: positiveBookingLimit(row["advancenum"]), UpdatedAt: snapshot.ObservedAt,
			SourceURL: snapshot.Source,
		}
		if validMetadataEntry(entry, now) {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func (c *Client) seedMetadataSnapshotLocked(now time.Time) error {
	entries, err := loadMetadataSnapshot(bundledMetadataSnapshot, c.rootURL, now)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if c.metadata == nil {
		c.metadata = make(map[int]metadataEntry)
	}
	if c.metadataNames == nil {
		c.metadataNames = make(map[int]string)
	}
	changed := false
	for _, entry := range entries {
		// Observed identities have no timestamp in version 1 caches. Even an
		// old conflicting name must therefore win over the bundled snapshot.
		if name := c.metadataNames[entry.VenueID]; name != "" && !sameVenueName(name, entry.VenueName) {
			continue
		}
		if local, ok := c.metadata[entry.VenueID]; ok {
			if !sameVenueName(local.VenueName, entry.VenueName) || !local.UpdatedAt.Before(entry.UpdatedAt) {
				continue
			}
		}
		c.metadata[entry.VenueID] = entry
		c.metadataNames[entry.VenueID] = entry.VenueName
		changed = true
	}
	if changed {
		return c.persistMetadataLocked()
	}
	return nil
}
