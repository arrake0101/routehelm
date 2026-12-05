package subscription

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func buildBenchSubscriptionPayload(n int) []byte {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb, "vless://11111111-2222-3333-4444-%012d@edge-%02d.example.com:443?encryption=none&security=reality&sni=www.cloudflare.com&fp=chrome&pbk=abcdefghijklmnop&sid=0102&type=tcp#JP-VLESS-%02d\n", i, i, i)
		case 1:
			fmt.Fprintf(&sb, "trojan://pass-bench-%03d@sg-%02d.example.com:443?sni=sg-%02d.example.com&alpn=h2#SG-Trojan-%02d\n", i, i, i, i)
		case 2:
			fmt.Fprintf(&sb, "hysteria2://hy2-pass-%03d@us-%02d.example.com:8443?sni=us-%02d.example.com&insecure=0#US-HY2-%02d\n", i, i, i, i)
		default:
			cred := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("2022-blake3-aes-128-gcm:benchkey%08d", i)))
			fmt.Fprintf(&sb, "ss://%s@hk-%02d.example.com:10443#HK-SS-%02d\n", cred, i, i)
		}
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(sb.String()))
	return []byte(encoded)
}

func buildBenchSingBoxConfig(n int) []byte {
	outbounds := make([]map[string]any, 0, n+3)
	tags := make([]string, 0, n)
	for i := 0; i < n; i++ {
		tag := fmt.Sprintf("node-%02d", i)
		tags = append(tags, tag)
		outbounds = append(outbounds, map[string]any{
			"type":        "trojan",
			"tag":         tag,
			"server":      fmt.Sprintf("198.51.100.%d", (i%200)+1),
			"server_port": 443,
			"password":    fmt.Sprintf("pw-%04d", i),
		})
	}
	outbounds = append(outbounds,
		map[string]any{"type": "selector", "tag": "Proxy", "outbounds": tags, "default": tags[0]},
		map[string]any{"type": "direct", "tag": "direct"},
	)
	doc := map[string]any{
		"inbounds": []map[string]any{
			{
				"type":    "tun",
				"tag":     "tun-in",
				"mtu":     1400,
				"address": []string{"172.19.0.1/30"},
			},
		},
		"outbounds": outbounds,
		"route": map[string]any{
			"final": "Proxy",
		},
	}
	raw, _ := json.Marshal(doc)
	return raw
}

var benchSubSink int

func BenchmarkParseSubscriptionPayload_50Nodes(b *testing.B) {
	payload := buildBenchSubscriptionPayload(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		nodes, _, _, err := ParseSubscriptionPayload(payload)
		if err != nil {
			b.Fatalf("ParseSubscriptionPayload: %v", err)
		}
		if len(nodes) != 50 {
			b.Fatalf("expected 50 nodes, got %d", len(nodes))
		}
		benchSubSink += len(nodes)
	}
}

func BenchmarkValidateSingBox112Config_50Outbounds(b *testing.B) {
	raw := buildBenchSingBoxConfig(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ValidateSingBox112Config(raw, true); err != nil {
			b.Fatalf("ValidateSingBox112Config: %v", err)
		}
		benchSubSink++
	}
}
