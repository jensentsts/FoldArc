package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestNativeProviderNames(t *testing.T) {
	data, err := os.ReadFile("../platform/name-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][4]json.RawMessage
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var query string
		row := locationEntry{size: -1}
		if json.Unmarshal(c[0], &query) != nil || json.Unmarshal(c[1], &row.name) != nil || json.Unmarshal(c[2], &row.directory) != nil {
			t.Fatal("invalid case")
		}
		got, ok := row.matchName(compileSearch(query))
		var expected any
		if err := json.Unmarshal(c[3], &expected); err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(expected)
		result, _ := json.Marshal(got)
		if !ok {
			result = []byte("null")
		}
		if string(result) != string(want) {
			t.Errorf("query %q name %q got %s want %s", query, row.name, result, want)
		}
	}
}

func TestProviderRefreshWhileSelected(t *testing.T) {
	v := view{Collection: true, Locations: []locationTile{{Name: "A", Picked: true}, {Name: "B"}, {Name: "C", Picked: true}}, LocationPicked: 3, LocationCount: 2, driveAnchor: 1}
	old := v.rememberLocations()
	v.Locations = []locationTile{{Name: "C"}, {Name: "A"}, {Name: "D"}}
	v.restoreLocations(old)
	if v.LocationCount != 2 || v.LocationPicked != 1 || v.driveAnchor != 2 || v.Locations[2].Picked {
		t.Fatal("selection changed on reorder")
	}
	v.Locations = v.Locations[1:]
	v.restoreLocations(old)
	if v.LocationCount != 1 || v.pickedVolume() != "A" {
		t.Fatal("wrong survivor")
	}
}

func TestRootProviderContract(t *testing.T) {
	root := systemRoot()
	if !root.collection() || root.filesystem() || root.parent() != "" || root.acceptsFiles() || root.capabilities().Files || root.displayIcon() == "" {
		t.Fatal(root)
	}
	for _, alias := range []string{root.address, root.collectionTitle} {
		dest, ok := resolveLocation(alias)
		if !ok || dest != root {
			t.Fatalf("%q resolved to %+v", alias, dest)
		}
	}
	if path, err := root.absolute(); err != nil || path != root.address {
		t.Fatal(path, err)
	}
	if describeLocation(recyclePath).transferable() {
		t.Fatal("external target entered file transfer")
	}
}

func TestLocationPreferenceMigration(t *testing.T) {
	for data, want := range map[string]bool{`{}`: true, `{"NewTabComputer":false}`: false, `{"NewTabComputer":true,"NewTabRoot":false}`: false, `{"NewTabRoot":true,"NewTabComputer":false}`: true} {
		p := defaults()
		if err := decodePreferences([]byte(data), &p); err != nil || p.NewTabRoot != want {
			t.Fatal(data, p.NewTabRoot, err)
		}
	}
}
func TestLocationPresentationIsolation(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	tile := locationTile{Name: t.TempDir(), Virtual: true, Title: "Provider", kind: "系统入口"}
	if tile.target().acceptsFiles() || tile.target().transferable() {
		t.Fatal("provider exposed file writes")
	}
	a.b = &book{file: systemRoot().address, local: true, kind: "folder", locations: []locationTile{tile}}
	a.list()
	v := a.present()
	if !v.Collection || v.Actions.Files || v.Actions.Create || v.Actions.Layout || len(v.Locations) != 1 || v.Locations[0].Title != tile.Title || len(v.Rows) != 0 || v.RootPreference == "" {
		t.Fatal("unexpected provider presentation")
	}
}

func TestCollectionHistoryCoordinates(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, local: true, kind: "folder", locations: []locationTile{
		{Name: "provider:alpha", Virtual: true, Title: "Alpha"},
		{Name: "provider:beta", Virtual: true, Title: "Beta"},
		{Name: "provider:gamma", Virtual: true, Title: "Gamma"},
	}}
	a.list()
	a.act(command{Op: "pickLocation", Index: 0})
	a.act(command{Op: "pickLocation", Index: 2, Mode: "range"})
	a.nav.scroll = 34.25
	saved := a.location()
	a.act(command{Op: "none"})
	a.b.locations[0], a.b.locations[2] = a.b.locations[2], a.b.locations[0]
	a.restoreRows(saved, nil)
	if a.v.LocationCount != 3 || a.v.LocationPicked != 1 || a.v.driveAnchor != 3 || a.v.ScrollDIP != 34.25 {
		t.Fatal("collection history lost multi-selection, focus, anchor or scroll")
	}
}
