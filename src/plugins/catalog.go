// Package plugins is the host-independent contract of a FoldArc shelf.
// The host, never the manifest, chooses storage paths and OS permissions.
package plugins

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

//go:embed clipboard.json station.json
var bundle embed.FS

// FilterBar chooses a host-owned surface. Manifests cannot supply script or commands.
type FilterBar string

func (f FilterBar) Placement() string {
	if f == "" {
		return "status"
	}
	return string(f)
}

type Manifest struct {
	FilterBar    FilterBar `json:"filterBar,omitempty"`
	API          int       `json:"api"`
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Version      string    `json:"version"`
	Source       string    `json:"source"`
	Icon         string    `json:"icon"`
	QuotaMiB     int       `json:"quotaMiB"`
	Days         int       `json:"days"`
	Capabilities []string  `json:"capabilities"`
}

var validID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Parse fails closed on unknown, duplicate or mixed-case field names.
// Both plugincheck and the embedded catalog use the same validation.
func Parse(data []byte) (Manifest, error) {
	var m Manifest
	if len(data) > 8192 {
		return m, errors.New("manifest exceeds 8192 bytes")
	}
	fields := map[string]any{"filterBar": &m.FilterBar, "api": &m.API, "id": &m.ID, "name": &m.Name, "version": &m.Version, "source": &m.Source, "icon": &m.Icon, "quotaMiB": &m.QuotaMiB, "days": &m.Days, "capabilities": &m.Capabilities}
	if err := decodeFields(data, fields, "filterBar"); err != nil {
		return Manifest{}, err
	}
	switch m.FilterBar.Placement() {
	case "toolbar", "status", "none":
	default:
		return Manifest{}, errors.New("invalid filterBar")
	}
	if m.API != 1 || !validID.MatchString(m.ID) {
		return Manifest{}, errors.New("expected api 1 and lowercase plugin id")
	}
	if strings.TrimSpace(m.Name) == "" || len([]rune(m.Name)) > 32 || m.Version == "" {
		return Manifest{}, errors.New("provide version and a 1–32 character name")
	}
	if !slices.Contains([]int{32, 128, 512, 2048}, m.QuotaMiB) || !slices.Contains([]int{1, 7, 30}, m.Days) {
		return Manifest{}, errors.New("unsupported quotaMiB or days")
	}
	icon := "station"
	want := []string{"files.import", "paste.user", "store.temporary"}
	switch m.Source {
	case "manual":
	case "clipboard":
		icon = "paste"
		want = []string{"history.read", "clipboard.restore", "store.private"}
		// v1.0 manifests have no user-initiated path recording grant.
		if slices.Contains(m.Capabilities, "history.paths") {
			want = append(want, "history.paths")
		}
	default:
		return Manifest{}, errors.New("unknown source")
	}
	if m.Icon != icon || !slices.Equal(want, m.Capabilities) {
		return Manifest{}, fmt.Errorf("%s requires icon %s and capabilities %v", m.Source, icon, want)
	}
	return m, nil
}

func Official(id string) Manifest {
	b, e := bundle.ReadFile(id + ".json")
	m, err := Parse(b)
	if e != nil || err != nil || m.ID != id {
		return Manifest{}
	}
	return m
}

func decodeFields(data []byte, fields map[string]any, optional ...string) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	first, e := dec.Token()
	if e != nil || first != json.Delim('{') {
		return errors.New("expected one JSON object")
	}

	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		if !ok || fields[name] == nil {
			return fmt.Errorf("unknown or duplicate key %q", name)
		}
		if err = dec.Decode(fields[name]); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		delete(fields, name)
	}
	if _, e = dec.Token(); e != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("expected end of manifest")
	}
	for _, name := range optional {
		delete(fields, name)
	}
	if len(fields) != 0 {
		return errors.New("missing required field, see manifest.schema.json")
	}
	return nil
}
