package config

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestCloneSettingsDeepCopyIsolation(t *testing.T) {
	orig := DefaultSettings()
	orig.Appearance.Overrides = map[string]string{"--bg": "#111"}
	orig.Export = &ExportSettings{RefundTicketLocale: "zh-CN"}
	orig.LocalProxy.TunExcludeProcesses = []string{"foo.exe", "bar.exe"}
	orig.Agent.Providers["custom"] = ProviderConfig{
		Kind:     "openai-compatible",
		Endpoint: "https://api.example.com/v1",
		Enabled:  true,
		Models:   []string{"m1", "m2"},
	}
	orig.Connectors = []ConnectorConfig{
		{
			ID:             "cf",
			Name:           "Cloudflare",
			BaseURL:        "https://api.cloudflare.com/client/v4",
			AllowedHosts:   []string{"api.cloudflare.com"},
			DefaultHeaders: map[string]string{"X-Test": "1"},
			SecretPaths:    []string{"/accounts"},
			Endpoints:      []ConnectorEndpoint{{Method: "GET", Path: "/zones"}},
			Scopes:         []string{"workers:write"},
			MissingScopes:  []string{"d1:read"},
		},
	}

	cp := cloneSettings(orig)
	if !reflect.DeepEqual(orig, cp) {
		t.Fatalf("clone mismatch:\norig=%+v\ncp  =%+v", orig, cp)
	}

	// Verify no reference type inside Settings shares backing memory with orig.
	assertNoSharedRefMemory(t, reflect.ValueOf(orig), reflect.ValueOf(cp), "Settings")

	// Mutate every cloned reference field and verify orig is unchanged.
	cp.Appearance.Overrides["--bg"] = "#fff"
	cp.Terminal.Snippets[0].Label = "mutated"
	cp.Export.RefundTicketLocale = "en-US"
	cp.LocalProxy.TunExcludeProcesses[0] = "mutated.exe"
	p := cp.Agent.Providers["custom"]
	p.Models[0] = "mutated-model"
	cp.Agent.Providers["custom"] = p
	cp.Agent.Providers["added"] = ProviderConfig{Kind: "openai"}
	cp.Connectors[0].AllowedHosts[0] = "evil.invalid"
	cp.Connectors[0].DefaultHeaders["X-Test"] = "2"
	cp.Connectors[0].SecretPaths[0] = "/mutated"
	cp.Connectors[0].Endpoints[0].Path = "/mutated"
	cp.Connectors[0].Scopes[0] = "mutated"
	cp.Connectors[0].MissingScopes[0] = "mutated"

	if orig.Appearance.Overrides["--bg"] != "#111" ||
		orig.Terminal.Snippets[0].Label == "mutated" ||
		orig.Export.RefundTicketLocale != "zh-CN" ||
		orig.LocalProxy.TunExcludeProcesses[0] != "foo.exe" ||
		orig.Agent.Providers["custom"].Models[0] != "m1" ||
		len(orig.Agent.Providers) == len(cp.Agent.Providers) ||
		orig.Connectors[0].AllowedHosts[0] != "api.cloudflare.com" ||
		orig.Connectors[0].DefaultHeaders["X-Test"] != "1" ||
		orig.Connectors[0].SecretPaths[0] != "/accounts" ||
		orig.Connectors[0].Endpoints[0].Path != "/zones" ||
		orig.Connectors[0].Scopes[0] != "workers:write" ||
		orig.Connectors[0].MissingScopes[0] != "d1:read" {
		t.Fatalf("mutation of clone leaked into original Settings")
	}
}

func assertNoSharedRefMemory(t *testing.T, a, b reflect.Value, path string) {
	t.Helper()
	switch a.Kind() {
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			f := a.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			assertNoSharedRefMemory(t, a.Field(i), b.Field(i), path+"."+f.Name)
		}
	case reflect.Pointer:
		if !a.IsNil() && !b.IsNil() {
			if a.Pointer() == b.Pointer() {
				t.Errorf("shared pointer at %s", path)
			}
			assertNoSharedRefMemory(t, a.Elem(), b.Elem(), path+"*")
		}
	case reflect.Slice:
		if a.Len() > 0 && b.Len() > 0 && a.Pointer() == b.Pointer() {
			t.Errorf("shared slice backing array at %s", path)
		}
		for i := 0; i < a.Len() && i < b.Len(); i++ {
			assertNoSharedRefMemory(t, a.Index(i), b.Index(i), path+"[]")
		}
	case reflect.Map:
		if !a.IsNil() && !b.IsNil() && a.Pointer() == b.Pointer() {
			t.Errorf("shared map at %s", path)
		}
		for _, k := range a.MapKeys() {
			assertNoSharedRefMemory(t, a.MapIndex(k), b.MapIndex(k), path+"[k]")
		}
	}
}

func BenchmarkConfigManagerGet(b *testing.B) {
	mgr, err := NewManager(filepath.Join(b.TempDir(), "settings.json"))
	if err != nil {
		b.Fatalf("NewManager: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := mgr.Get()
		if s.Schema == "" {
			b.Fatal("empty schema")
		}
	}
}
