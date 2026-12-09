package managedproxy

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestProtocolOptionsSurviveImportStoreAndRuntime(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"xudp", "xudp: true"},
		{"xudp-false", "xudp: false"},
		{"omitted", ""},
		{"packet-encoding", "packet-encoding: xudp"},
		{"both", "xudp: true, packet-encoding: packetaddr"},
		{"packet-addr", "packet-addr: true"},
		{"core-key-variant", "XUDP: true, packet_encoding: xudp"},
		{"extra-options", "future-option: {enabled: true}, xhttp-opts: {path: /tunnel, headers: {X-Custom-Header: value}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			s, err := Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			// X25519's base point is a valid public key; no real node is used.
			data := `proxies: [{name: example, type: vless, server: example.com, port: 443, uuid: 00000000-0000-4000-8000-000000000000, tls: true, servername: example.com, udp: true, reality-opts: {public-key: CQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA, short-id: "0123456789abcdef", support-x25519mlkem768: true}, ` + tc.fields + `}]`
			if err := s.Import("feedback", "", []byte(data), "feedback", 0, ""); err != nil {
				t.Fatal(err)
			}
			s.Selected = s.Sources[0].Nodes[0].ID
			if err := s.Save(profile); err != nil {
				t.Fatal(err)
			}
			loaded, err := Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := loaded.Runtime(profile)
			if err != nil {
				t.Fatal(err)
			}
			var original, generated struct{ Proxies []map[string]any }
			if err := yaml.Unmarshal([]byte(data), &original); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(runtime, &generated); err != nil || len(generated.Proxies) != 1 {
				t.Fatal("runtime lost the imported node", err)
			}
			want := original.Proxies[0]
			want["name"], want["udp"] = loaded.Selected, false
			// A hostname server turns on top-level ipv6; Cage then prefers IPv4.
			want["ip-version"] = "ipv4-prefer"
			// The one field import adds: REALITY's default fingerprint (#1260).
			want["client-fingerprint"] = "chrome"
			if !reflect.DeepEqual(generated.Proxies[0], want) {
				t.Fatal("protocol fields changed during import, persistence or runtime generation")
			}
			if os.Getenv("CAGE_PROXY_INTEGRATION") == "1" {
				if err := Validate(context.Background(), profile, loaded); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// #1097: VLESS XHTTP YAML is handed to the bundled core unchanged. Cage does not
// judge XHTTP parameters itself; the pinned mihomo v1.19.33 implements xhttp in
// adapter/outbound/vless.go, and its `-t` check accepts stream-one with a path
// but rejects the same node with download-settings. Neither result says the
// server is reachable; that is left to apply and exit verification.
const xhttpNode = `proxies: [{name: xhttp, type: vless, server: example.com, port: 443, uuid: 00000000-0000-4000-8000-000000000000, tls: true, servername: example.com, network: xhttp, xhttp-opts: {mode: stream-one, path: /private-path%s}}]`

func TestVLESSXHTTPYAMLReachesCoreUnchanged(t *testing.T) {
	for _, tc := range []struct{ name, extra string }{
		{"stream-one", ""},
		{"download-settings", ", download-settings: {path: /private-download}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			s, err := Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			data := fmt.Sprintf(xhttpNode, tc.extra)
			if err := s.Import("xhttp", "", []byte(data), "xhttp", 0, ""); err != nil {
				t.Fatal("static import boundary rejected an XHTTP node", err)
			}
			if len(s.Sources[0].Nodes) != 1 || len(s.Sources[0].Skipped) != 0 {
				t.Fatalf("XHTTP node was skipped: %+v", s.Sources[0].Skipped)
			}
			s.Selected = s.Sources[0].Nodes[0].ID
			runtime, err := s.Runtime(profile)
			if err != nil {
				t.Fatal(err)
			}
			var original, generated struct{ Proxies []map[string]any }
			if err := yaml.Unmarshal([]byte(data), &original); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(runtime, &generated); err != nil || len(generated.Proxies) != 1 {
				t.Fatal("runtime lost the XHTTP node", err)
			}
			want := original.Proxies[0]
			want["name"], want["udp"] = s.Selected, false
			// A hostname server turns on top-level ipv6; Cage then prefers IPv4.
			want["ip-version"] = "ipv4-prefer"
			if !reflect.DeepEqual(generated.Proxies[0], want) {
				t.Fatal("XHTTP transport fields changed before core validation")
			}
		})
	}
}

func TestBundledCoreValidatesVLESSXHTTPParameters(t *testing.T) {
	if os.Getenv("CAGE_PROXY_INTEGRATION") != "1" {
		t.Skip("requires a test binary beside the bundled Mihomo")
	}
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"stream-one-path", "", true},
		{"stream-one-download-settings", ", download-settings: {path: /private-download}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			s, _ := Load(profile)
			if err := s.Import("xhttp", "", []byte(fmt.Sprintf(xhttpNode, tc.extra)), "xhttp", 0, ""); err != nil {
				t.Fatal(err)
			}
			s.Selected = s.Sources[0].Nodes[0].ID
			err := Validate(context.Background(), profile, s)
			if tc.valid && err != nil {
				t.Fatal("bundled core rejected a valid XHTTP node", err)
			}
			if !tc.valid && (err == nil || !strings.Contains(err.Error(), "Mihomo") || strings.Contains(err.Error(), "private-")) {
				t.Fatal("bundled core did not safely reject invalid XHTTP parameters", err)
			}
		})
	}
}

func TestImportBoundaryRecognizesCoreKeyVariants(t *testing.T) {
	for _, fields := range []string{
		"interface_name: private-interface",
		"INTERFACE-NAME: private-interface",
		"Routing_Mark: 42",
		"CA: /private/ca.pem",
		"ca_path: /private/ca.pem",
		"Certificate: /private/client.pem",
		"PRIVATE_KEY: /private/key.pem",
		"xhttp-opts: {download-settings: {PRIVATE_KEY: /private/key.pem}}",
		"plugin-opts: {Certificate: /private/client.pem}",
		"future-option: [{TLS_OPTS: {CA: /private/ca.pem}}]",
		"xhttp-opts: {123: value, download-settings: {PRIVATE_KEY: /private/key.pem}}",
		"DIALER_PROXY: DIRECT",
		"dialer-proxy: DIRECT, DIALER_PROXY: private-target",
		"udp: false, UDP: true",
		"NAME: private-other-name",
	} {
		t.Run(fields, func(t *testing.T) {
			data := "proxies: [{name: example, type: http, server: example.com, port: 443, " + fields + "}]"
			if _, err := Parse([]byte(data), "test"); err == nil || strings.Contains(err.Error(), "private-") {
				t.Fatal("unsafe or ambiguous fields were accepted, or values leaked", err)
			}
		})
	}
	data := `proxies:
 - {NAME: entry, TYPE: http, SERVER: example.com, port: 8080, UDP: true}
 - {name: exit, type: http, server: example.com, port: 8081, DIALER_PROXY: entry, ws-opts: {PATH: /tunnel}}
`
	nodes, err := Parse([]byte(data), "test")
	if err != nil || len(nodes) != 2 {
		t.Fatal("valid key variants rejected", err)
	}
	if nodes[0].Config["udp"] != false || nodes[0].Config["UDP"] != nil || nodes[1].Config["dialer-proxy"] != nodes[0].ID || nodes[1].Config["DIALER_PROXY"] != nil {
		t.Fatal("key variants escaped Cage's UDP policy or chain namespacing")
	}
}

func TestCoreRejectsInvalidProtocolParameterAfterImport(t *testing.T) {
	if os.Getenv("CAGE_PROXY_INTEGRATION") != "1" {
		t.Skip("requires a test binary beside the bundled Mihomo")
	}
	profile := t.TempDir()
	s, _ := Load(profile)
	data := `proxies: [{name: example, type: vless, server: example.com, port: 443, uuid: 00000000-0000-4000-8000-000000000000, xudp: {invalid: private-value}}]`
	if err := s.Import("feedback", "", []byte(data), "feedback", 0, ""); err != nil {
		t.Fatal("protocol validation should be left to the core", err)
	}
	s.Selected = s.Sources[0].Nodes[0].ID
	err := Validate(context.Background(), profile, s)
	if err == nil || !strings.Contains(err.Error(), "Mihomo") || strings.Contains(err.Error(), "private-value") {
		t.Fatal("core validation did not reject the invalid parameter safely", err)
	}
}

// REALITY servers that expect the X25519MLKEM768 key share Xray clients send
// by default fail an X25519-only hello with "REALITY authentication failed".
// Imports and nodes stored by older versions both get the share; a value set
// in the node, in any key spelling the core accepts, is kept.
func TestRealityOffersPostQuantumKeyShareByDefault(t *testing.T) {
	const node = `proxies: [{name: r, type: vless, server: 203.0.113.10, port: 443, uuid: 00000000-0000-4000-8000-000000000000, tls: true, servername: example.com, reality-opts: {public-key: CQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA, short-id: "01"%s}}, {name: t, type: trojan, server: 203.0.113.11, port: 443, password: secret}]`
	runtimeOpts := func(t *testing.T, s Store) map[string]any {
		t.Helper()
		var cfg struct{ Proxies []map[string]any }
		raw, err := s.Runtime(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		var opts map[string]any
		for _, proxy := range cfg.Proxies {
			if proxy["type"] == "trojan" {
				if _, set := proxy["reality-opts"]; set {
					t.Fatal("a node without REALITY gained reality-opts")
				}
				continue
			}
			opts, _ = proxy["reality-opts"].(map[string]any)
		}
		if opts == nil {
			t.Fatal("runtime lost the REALITY node")
		}
		return opts
	}
	for _, tc := range []struct {
		name, extra, key string
		want             any
	}{
		{"omitted", "", "support-x25519mlkem768", true},
		{"explicit-false", ", support-x25519mlkem768: false", "support-x25519mlkem768", false},
		{"core-key-variant", ", support_x25519mlkem768: false", "support_x25519mlkem768", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := Load(t.TempDir())
			if err := s.Import("r", "", []byte(fmt.Sprintf(node, tc.extra)), "r", 0, ""); err != nil {
				t.Fatal(err)
			}
			s.Selected = s.Sources[0].Nodes[0].ID
			stored, _ := s.Sources[0].Nodes[0].Config["reality-opts"].(map[string]any)
			if stored[tc.key] != tc.want {
				t.Fatalf("imported %s=%v, want %v", tc.key, stored[tc.key], tc.want)
			}
			opts := runtimeOpts(t, s)
			if opts[tc.key] != tc.want {
				t.Fatalf("runtime %s=%v, want %v", tc.key, opts[tc.key], tc.want)
			}
			if tc.key != "support-x25519mlkem768" {
				if _, added := opts["support-x25519mlkem768"]; added {
					t.Fatal("runtime added a second spelling of the key-share option")
				}
			}
		})
	}
	t.Run("stored-by-older-version", func(t *testing.T) {
		s, _ := Load(t.TempDir())
		if err := s.Import("r", "", []byte(fmt.Sprintf(node, "")), "r", 0, ""); err != nil {
			t.Fatal(err)
		}
		s.Selected = s.Sources[0].Nodes[0].ID
		stored := s.Sources[0].Nodes[0].Config["reality-opts"].(map[string]any)
		delete(stored, "support-x25519mlkem768")
		if opts := runtimeOpts(t, s); opts["support-x25519mlkem768"] != true {
			t.Fatalf("runtime did not offer the key share for an older node: %v", opts)
		}
		if _, changed := stored["support-x25519mlkem768"]; changed {
			t.Fatal("runtime changed the stored node")
		}
	})
}
