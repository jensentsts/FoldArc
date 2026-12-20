package plugins

import (
	"encoding/json"
	"os"
	"testing"
)

func TestFilterPlacement(t *testing.T) {
	m := Official("station")
	for _, value := range []FilterBar{"", "status", "toolbar", "none", "script"} {
		m.FilterBar = value
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := Parse(data)
		if value == "script" {
			if err == nil {
				t.Fatal("unsupported placement")
			}
		} else if err != nil || parsed.FilterBar.Placement() != value.Placement() {
			t.Fatal(value, err)
		}
	}
}

func TestOfficialContracts(t *testing.T) {
	for _, id := range []string{"station", "clipboard"} {
		m := Official(id)
		b, e := json.Marshal(m)
		if _, err := Parse(b); e != nil || err != nil {
			t.Fatal(id, e, err)
		}
		for _, mutate := range []func(*Manifest){
			func(m *Manifest) { m.ID = "../station" },
			func(m *Manifest) { m.Source = "script" },
			func(m *Manifest) { m.Capabilities = append(m.Capabilities, "execute") },
			func(m *Manifest) { m.QuotaMiB = -1 },
			func(m *Manifest) { m.API++ },
		} {
			v := m
			mutate(&v)
			raw, _ := json.Marshal(v)
			if _, e = Parse(raw); e == nil {
				t.Fatalf("invalid manifest accepted %s", raw)
			}
		}
		for _, bad := range [][]byte{append(b, '0'), append([]byte("{\"network\":true,"), b[1:]...), append([]byte("{\"id\":\"hidden\","), b[1:]...)} {
			if _, e = Parse(bad); e == nil {
				t.Fatal("ignored key or trailing value")
			}
		}
	}
	schema, e := os.ReadFile("manifest.schema.json")
	if e != nil || !json.Valid(schema) {
		t.Fatal("schema", e)
	}
}
