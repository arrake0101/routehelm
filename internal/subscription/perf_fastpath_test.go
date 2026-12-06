package subscription

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestParseSubscriptionPayload_DefaultPublicConfigKeys(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		uri      string
		wantPub  map[string]any
		wantSec  string
		wantName string
	}{
		{
			name: "anytls_defaults_insecure_false",
			uri:  "anytls://secret-pw@any.example.com:8443#AnyTLS-01",
			wantPub: map[string]any{
				"insecure": false,
			},
			wantSec:  `{"password":"secret-pw"}`,
			wantName: "AnyTLS-01",
		},
		{
			name: "anytls_insecure_case_insensitive_true",
			uri:  "anytls://user:override-pw@any.example.com:8443?sni=any.example.com&insecure=TRUE&alpn=h2#AnyTLS-02",
			wantPub: map[string]any{
				"sni":      "any.example.com",
				"alpn":     "h2",
				"insecure": true,
			},
			wantSec:  `{"password":"override-pw"}`,
			wantName: "AnyTLS-02",
		},
		{
			name: "hysteria2_defaults_insecure_false",
			uri:  "hysteria2://hy2-pw@hy.example.com:443#HY2-01",
			wantPub: map[string]any{
				"insecure": false,
			},
			wantSec:  `{"password":"hy2-pw"}`,
			wantName: "HY2-01",
		},
		{
			name: "hy2_user_pass_and_obfs_password",
			uri:  "hy2://u1:p2@hy.example.com:443?sni=hy.example.com&obfs=salamander&obfs-password=opw&insecure=True",
			wantPub: map[string]any{
				"sni":      "hy.example.com",
				"obfs":     "salamander",
				"insecure": true,
			},
			wantSec:  `{"obfs_password":"opw","password":"u1:p2"}`,
			wantName: "HY2-hy.example.com:443",
		},
		{
			name: "trojan_defaults_tcp_and_insecure_false",
			uri:  "trojan://tj-pw@tj.example.com:443#TJ-01",
			wantPub: map[string]any{
				"type":     "tcp",
				"insecure": false,
			},
			wantSec:  `{"password":"tj-pw"}`,
			wantName: "TJ-01",
		},
		{
			name: "trojan_insecure_requires_1_not_true",
			uri:  "trojan://tj-pw@tj.example.com:443?insecure=true&peer=peer.example.com#TJ-02",
			wantPub: map[string]any{
				"type":     "tcp",
				"sni":      "peer.example.com",
				"insecure": false,
			},
			wantSec:  `{"password":"tj-pw"}`,
			wantName: "TJ-02",
		},
		{
			name: "trojan_allowInsecure_1",
			uri:  "trojan://tj-pw@tj.example.com:443?allowInsecure=1&type=ws&path=/ws&host=cdn.example.com#TJ-03",
			wantPub: map[string]any{
				"type":     "ws",
				"path":     "/ws",
				"host":     "cdn.example.com",
				"insecure": true,
			},
			wantSec:  `{"password":"tj-pw"}`,
			wantName: "TJ-03",
		},
		{
			name: "vless_defaults_tcp_only",
			uri:  "vless://11111111-2222-3333-4444-555555555555@vl.example.com:443",
			wantPub: map[string]any{
				"type": "tcp",
			},
			wantSec:  `{"uuid":"11111111-2222-3333-4444-555555555555"}`,
			wantName: "VLESS-vl.example.com:443",
		},
		{
			name: "vless_whitespace_type_defaults_to_tcp",
			uri:  "vless://11111111-2222-3333-4444-555555555555@vl.example.com:443?type=%20%20&sni=&peer=fallback.example.com#VL-02",
			wantPub: map[string]any{
				"type": "tcp",
				"sni":  "fallback.example.com",
			},
			wantSec:  `{"uuid":"11111111-2222-3333-4444-555555555555"}`,
			wantName: "VL-02",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes, fmtDet, warns, err := ParseSubscriptionPayload([]byte(tc.uri))
			if err != nil {
				t.Fatalf("ParseSubscriptionPayload(%q) err=%v", tc.uri, err)
			}
			if fmtDet != "uri_plain" || len(nodes) != 1 || len(warns) != 0 {
				t.Fatalf("unexpected result: fmt=%q len=%d warns=%v", fmtDet, len(nodes), warns)
			}
			got := nodes[0]
			if got.Name != tc.wantName {
				t.Fatalf("Name=%q, want %q", got.Name, tc.wantName)
			}
			if !reflect.DeepEqual(got.PublicConfig, tc.wantPub) {
				t.Fatalf("PublicConfig=%#v, want %#v", got.PublicConfig, tc.wantPub)
			}
			if got.SecretPayload != tc.wantSec {
				t.Fatalf("SecretPayload=%q, want %q", got.SecretPayload, tc.wantSec)
			}
		})
	}
}

func TestParseSubscriptionPayload_URLUnescapeAndControlCharParity(t *testing.T) {
	t.Parallel()

	t.Run("userinfo_plus_and_percent_escapes", func(t *testing.T) {
		uris := strings.Join([]string{
			"trojan://a+b@tj1.example.com:443#T1",
			"trojan://a%2Bb%20c+d@tj2.example.com:443#T2",
			"anytls://u+1:p+2@any1.example.com:443#A1",
			"hysteria2://u+1:p+2@hy1.example.com:443#H1",
		}, "\n")
		nodes, _, warns, err := ParseSubscriptionPayload([]byte(uris))
		if err != nil || len(nodes) != 4 || len(warns) != 0 {
			t.Fatalf("got len=%d warns=%v err=%v", len(nodes), warns, err)
		}
		wantSecrets := []string{
			`{"password":"a+b"}`,
			`{"password":"a+b c+d"}`,
			`{"password":"p+2"}`,
			`{"password":"u+1:p+2"}`,
		}
		for i, want := range wantSecrets {
			if nodes[i].SecretPayload != want {
				t.Fatalf("node[%d] SecretPayload=%q, want %q", i, nodes[i].SecretPayload, want)
			}
		}
	})

	t.Run("fragment_and_query_unescape", func(t *testing.T) {
		uris := strings.Join([]string{
			"trojan://pw@h1.example.com:443#JP+Tokyo+01",
			"trojan://pw@h2.example.com:443#%E6%97%A5%E6%9C%AC+02",
			"trojan://pw@h3.example.com:443#%2520hi",
			"trojan://pw@h4.example.com:443#%2B",
			"vless://11111111-2222-3333-4444-555555555555@h5.example.com:443?path=%2Fws%3Fed%3D2048&host=a+b.example.com&sni=first.com&sni=second.com&peer=peer.com#VL",
			"vless://11111111-2222-3333-4444-555555555555@h6.example.com:443?sni=bad;x=1&peer=good.com#VL2",
			"vless://11111111-2222-3333-4444-555555555555@h7.example.com:443?sni=%ZZ&sni=valid.com#VL3",
		}, "\n")
		nodes, _, warns, err := ParseSubscriptionPayload([]byte(uris))
		if err != nil || len(nodes) != 7 || len(warns) != 0 {
			t.Fatalf("got len=%d warns=%v err=%v", len(nodes), warns, err)
		}
		if nodes[0].Name != "JP Tokyo 01" || nodes[0].Region != "JP" {
			t.Fatalf("node[0] got name=%q region=%q", nodes[0].Name, nodes[0].Region)
		}
		if nodes[1].Name != "日本 02" || nodes[1].Region != "JP" {
			t.Fatalf("node[1] got name=%q region=%q", nodes[1].Name, nodes[1].Region)
		}
		if nodes[2].Name != " hi" {
			t.Fatalf("node[2] double-encoded frag got %q, want %q", nodes[2].Name, " hi")
		}
		if nodes[3].Name != " " {
			t.Fatalf("node[3] %%2B frag got %q, want %q", nodes[3].Name, " ")
		}
		if nodes[4].PublicConfig["path"] != "/ws?ed=2048" || nodes[4].PublicConfig["host"] != "a b.example.com" || nodes[4].PublicConfig["sni"] != "first.com" {
			t.Fatalf("node[4] pub=%#v", nodes[4].PublicConfig)
		}
		if nodes[5].PublicConfig["sni"] != "good.com" {
			t.Fatalf("node[5] semicolon-skipped sni=%#v", nodes[5].PublicConfig)
		}
		if nodes[6].PublicConfig["sni"] != "valid.com" {
			t.Fatalf("node[6] bad-escape-skipped sni=%#v", nodes[6].PublicConfig)
		}
	})

	t.Run("reject_control_chars_and_invalid_escapes", func(t *testing.T) {
		badURIs := []string{
			"vless://SECRET_CTL_1@host.example.com:443?sni=a\x00b#N",
			"trojan://SECRET_CTL_2@host.example.com:443?sni=a\x1fb#N",
			"hysteria2://SECRET_CTL_3@host.example.com:443?sni=bad\x7fname#N",
			"anytls://SECRET_CTL_4@host.example.com:443/path\x07#N",
			"trojan://SECRET_ESC_1@host.example.com:443#%ZZ",
			"vless://SECRET_ESC_2@host.example.com:443/%ZZ#N",
			"trojan://SECRET_ESC_3%ZZ@host.example.com:443#N",
			"vless://SECRET_HOST_1@bad host:443#N",
			"trojan://SECRET_PORT_1@host.example.com:99999#N",
			"trojan://SECRET_PORT_2@host.example.com:0#N",
		}
		raw := strings.Join(badURIs, "\n")
		nodes, _, warns, err := ParseSubscriptionPayload([]byte(raw))
		if err != nil {
			t.Fatalf("ParseSubscriptionPayload err=%v", err)
		}
		if len(nodes) != 0 {
			t.Fatalf("expected 0 valid nodes, got %d: %+v", len(nodes), nodes)
		}
		if len(warns) != len(badURIs) {
			t.Fatalf("expected %d warnings, got %d: %v", len(badURIs), len(warns), warns)
		}
		for _, w := range warns {
			if strings.Contains(w, "SECRET_") {
				t.Fatalf("warning leaked secret: %q", w)
			}
		}

		fragCtlURI := "hysteria2://pw@host.example.com:443#bad\x7fname"
		_, urlErr := url.Parse(fragCtlURI)
		_, parseErr := parseHysteria2URI(fragCtlURI)
		if (urlErr == nil) != (parseErr == nil) {
			t.Fatalf("fragment CTL parity mismatch: url.Parse=%v parseHysteria2URI=%v", urlErr, parseErr)
		}
	})

	t.Run("secret_json_escaping_and_long_values", func(t *testing.T) {
		longPW := strings.Repeat("a", 150)
		specialPW := `pw<"'>&\é`
		ssCred := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:" + specialPW))
		ssLong := base64.StdEncoding.EncodeToString([]byte("custom-cipher:" + longPW))
		uris := strings.Join([]string{
			"trojan://" + url.PathEscape(specialPW) + "@h1.example.com:443#S1",
			"trojan://" + longPW + "@h2.example.com:443#S2",
			"hysteria2://pw1@h3.example.com:443?obfs=salamander&obfs-password=" + url.QueryEscape(specialPW) + "#S3",
			"ss://" + ssCred + "@h4.example.com:8388#S4",
			"ss://" + ssLong + "@[2001:db8::1]:8388#S5",
		}, "\n")
		nodes, _, warns, err := ParseSubscriptionPayload([]byte(uris))
		if err != nil || len(nodes) != 5 || len(warns) != 0 {
			t.Fatalf("got len=%d warns=%v err=%v", len(nodes), warns, err)
		}
		wantJSON := func(m map[string]string) string {
			b, _ := json.Marshal(m)
			return string(b)
		}
		if nodes[0].SecretPayload != wantJSON(map[string]string{"password": specialPW}) {
			t.Fatalf("node[0] sec=%q want=%q", nodes[0].SecretPayload, wantJSON(map[string]string{"password": specialPW}))
		}
		if nodes[1].SecretPayload != wantJSON(map[string]string{"password": longPW}) {
			t.Fatalf("node[1] sec=%q", nodes[1].SecretPayload)
		}
		if nodes[2].SecretPayload != wantJSON(map[string]string{"password": "pw1", "obfs_password": specialPW}) {
			t.Fatalf("node[2] sec=%q want=%q", nodes[2].SecretPayload, wantJSON(map[string]string{"password": "pw1", "obfs_password": specialPW}))
		}
		if nodes[3].SecretPayload != wantJSON(map[string]string{"password": specialPW}) {
			t.Fatalf("node[3] sec=%q want=%q", nodes[3].SecretPayload, wantJSON(map[string]string{"password": specialPW}))
		}
		if nodes[4].Server != "2001:db8::1" || nodes[4].PublicConfig["method"] != "custom-cipher" || nodes[4].SecretPayload != wantJSON(map[string]string{"password": longPW}) {
			t.Fatalf("node[4] got=%+v", nodes[4])
		}
	})
}

func TestParseSubscriptionPayload_Base64VariantsAndGolden50Nodes(t *testing.T) {
	t.Parallel()

	sample := "trojan://pw1@jp.example.com:443?sni=jp.example.com#JP-01\n" +
		"vless://11111111-2222-3333-4444-555555555555@sg.example.com:443?security=reality&sni=www.apple.com#SG-02\n"

	encodedVariants := []struct {
		name string
		raw  string
	}{
		{"std_padded", base64.StdEncoding.EncodeToString([]byte(sample))},
		{"std_raw", base64.RawStdEncoding.EncodeToString([]byte(sample))},
		{"url_padded", base64.URLEncoding.EncodeToString([]byte(sample))},
		{"url_raw", base64.RawURLEncoding.EncodeToString([]byte(sample))},
		{"std_with_crlf_and_spaces", "  " + base64.StdEncoding.EncodeToString([]byte(sample))[:20] + "\r\n\t " + base64.StdEncoding.EncodeToString([]byte(sample))[20:] + "\n"},
	}

	for _, tc := range encodedVariants {
		t.Run(tc.name, func(t *testing.T) {
			nodes, fmtDet, warns, err := ParseSubscriptionPayload([]byte(tc.raw))
			if err != nil || fmtDet != "uri_base64" || len(nodes) != 2 || len(warns) != 0 {
				t.Fatalf("variant %s: fmt=%q len=%d warns=%v err=%v", tc.name, fmtDet, len(nodes), warns, err)
			}
		})
	}

	rawTrunc := base64.StdEncoding.EncodeToString([]byte("trojan://pw@a.co:443#X"))
	if strings.HasSuffix(rawTrunc, "==") {
		oneMissing := rawTrunc[:len(rawTrunc)-1]
		if dec, ok := tryDecodeBase64Text(oneMissing); !ok || dec != "trojan://pw@a.co:443#X" {
			t.Fatalf("expected truncated-pad base64 decode, got ok=%v dec=%q", ok, dec)
		}
	}

	payload50 := buildBenchSubscriptionPayload(50)
	nodes, fmtDet, warns, err := ParseSubscriptionPayload(payload50)
	if err != nil || fmtDet != "uri_base64" || len(nodes) != 50 || len(warns) != 0 {
		t.Fatalf("50-node parse: fmt=%q len=%d warns=%v err=%v", fmtDet, len(nodes), warns, err)
	}
	for i, n := range nodes {
		wantFP := computeStableFingerprint(n.Protocol, n.Server, n.Port, n.PublicConfig)
		if n.StableFingerprint != wantFP {
			t.Fatalf("node[%d] fp=%q != %q", i, n.StableFingerprint, wantFP)
		}
		switch i % 4 {
		case 0:
			if n.Protocol != "vless" || n.Region != "JP" || n.PublicConfig["type"] != "tcp" || n.PublicConfig["security"] != "reality" || n.PublicConfig["fp"] != "chrome" {
				t.Fatalf("node[%d] unexpected vless: %+v", i, n)
			}
		case 1:
			if n.Protocol != "trojan" || n.Region != "SG" || n.PublicConfig["type"] != "tcp" || n.PublicConfig["insecure"] != false || n.PublicConfig["alpn"] != "h2" {
				t.Fatalf("node[%d] unexpected trojan: %+v", i, n)
			}
		case 2:
			if n.Protocol != "hysteria2" || n.Region != "US" || n.PublicConfig["insecure"] != false {
				t.Fatalf("node[%d] unexpected hy2: %+v", i, n)
			}
		default:
			if n.Protocol != "shadowsocks" || n.Region != "HK" || n.PublicConfig["method"] != "2022-blake3-aes-128-gcm" {
				t.Fatalf("node[%d] unexpected ss: %+v", i, n)
			}
		}
	}
}

func TestParseSubscriptionPayload_ArenaOverflowAndSpecialQuery(t *testing.T) {
	t.Parallel()

	rawLines := []string{
		"vless://11111111-2222-3333-4444-000000000001@edge-eq.example.com:443?pbk=abc==&sid=0102&sni=edge-eq.example.com#JP-VLESS-00 2x",
		"trojan://p&ss-word@sg-amp.example.com:443?sni=sg-amp.example.com#SG-Trojan-01 x0.5",
		"hysteria2://hy2pass@us-mult.example.com:8443?sni=us-mult.example.com#US-HY2-02 1.5倍",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:ss&pass")) + "@hk-amp.example.com:10443#HK-SS-03 3x",
	}
	nodes, fmtDet, warns, err := ParseSubscriptionPayload([]byte(strings.Join(rawLines, "\n")))
	if err != nil || fmtDet != "uri_plain" || len(warns) != 0 || len(nodes) != 4 {
		t.Fatalf("special query parse failed: fmt=%q len=%d warns=%v err=%v", fmtDet, len(nodes), warns, err)
	}
	if nodes[0].PublicConfig["pbk"] != "abc==" || nodes[0].Region != "JP" || nodes[0].Multiplier != "2x" {
		t.Fatalf("node[0] mismatch: %+v", nodes[0])
	}
	wantAmpSecret := `{"password":"p\u0026ss-word"}`
	if nodes[1].SecretPayload != wantAmpSecret || nodes[1].Region != "SG" || nodes[1].Multiplier != "0.5x" {
		t.Fatalf("node[1] mismatch: secret=%q region=%q mult=%q", nodes[1].SecretPayload, nodes[1].Region, nodes[1].Multiplier)
	}
	if nodes[2].Region != "US" || nodes[2].Multiplier != "1.5x" {
		t.Fatalf("node[2] mismatch: %+v", nodes[2])
	}
	if nodes[3].SecretPayload != `{"password":"ss\u0026pass"}` || nodes[3].Region != "HK" || nodes[3].Multiplier != "3x" {
		t.Fatalf("node[3] mismatch: %+v", nodes[3])
	}

	var sb strings.Builder
	longUUID := strings.Repeat("a", 90)
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&sb, "vless://%s-%03d@o-%03d.example.com:443?sni=s-%03d.example.com&pbk=p-%03d&sid=d-%03d&path=/p/%03d&host=h-%03d.example.com#US-Over-%03d\n",
			longUUID, i, i, i, i, i, i, i, i)
	}
	overNodes, _, overWarns, err := ParseSubscriptionPayload([]byte(sb.String()))
	if err != nil || len(overWarns) != 0 || len(overNodes) != 80 {
		t.Fatalf("arena overflow parse failed: len=%d warns=%v err=%v", len(overNodes), overWarns, err)
	}
	for i, n := range overNodes {
		if n.PublicConfig["sni"] != fmt.Sprintf("s-%03d.example.com", i) ||
			n.PublicConfig["pbk"] != fmt.Sprintf("p-%03d", i) ||
			n.PublicConfig["shortId"] != fmt.Sprintf("d-%03d", i) ||
			n.PublicConfig["path"] != fmt.Sprintf("/p/%03d", i) ||
			n.PublicConfig["host"] != fmt.Sprintf("h-%03d.example.com", i) {
			t.Fatalf("overflow node[%d] PublicConfig corrupted: %+v", i, n.PublicConfig)
		}
		wantFP := computeStableFingerprint(n.Protocol, n.Server, n.Port, n.PublicConfig)
		if n.StableFingerprint != wantFP {
			t.Fatalf("overflow node[%d] fp=%q != %q", i, n.StableFingerprint, wantFP)
		}
	}
}

func TestExtractRateMultiplierAndInferRegion_Parity(t *testing.T) {
	t.Parallel()

	multCases := []struct {
		in   string
		want string
	}{
		{"JP-VLESS-00", ""},
		{"Proxy-01", ""},
		{"Lux-Node-02", ""},
		{"HK 0.5x", "0.5x"},
		{"HK x1.5", "1.5x"},
		{"US 1x", ""},
		{"US 1.0x", ""},
		{"SG 2倍", "2x"},
		{"JP ×2", "2x"},
		{"JP 3×", "3x"},
		{"TW 倍率：2.5", "2.5x"},
		{"TooHigh 25x", ""},
		{"Zero 0x", ""},
	}
	for _, tc := range multCases {
		if got := ExtractRateMultiplier(tc.in); got != tc.want {
			t.Fatalf("ExtractRateMultiplier(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}

	regionCases := []struct {
		in   string
		want string
	}{
		{"US-Tokyo", "JP"},
		{"US-Ok-01", "US"},
		{"SG-香港", "HK"},
		{"jp-lower-01", "JP"},
		{"JP-VLESS-00", "JP"},
		{"HK-SS-03", "HK"},
		{"SG-Trojan-01", "SG"},
		{"US-HY2-02", "US"},
		{"frankfurt-edge", "DE"},
		{"🇺🇸 美西 01", "US"},
		{" GB 01", ""},
		{" GB-01", "GB"},
		{" UK-01", "GB"},
		{" UK", "GB"},
		{"[GB]", "GB"},
		{"DE_01", ""},
		{"UK_01", ""},
		{strings.Repeat("a", 140) + "JP-01", "JP"},
		{"Generic-Edge-01", ""},
	}
	for _, tc := range regionCases {
		if got := inferRegion(tc.in); got != tc.want {
			t.Fatalf("inferRegion(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}

	for _, r := range regionRules {
		for _, p := range r.asciiUpperPat {
			if p.mask&r.fastMaskA != r.fastMaskA && p.mask&r.fastMaskB != r.fastMaskB && p.mask&r.fastMaskC != r.fastMaskC {
				t.Fatalf("rule %s pattern %q does not satisfy fastMaskA/B/C", r.code, p.pat)
			}
			if got := inferRegion("prefix-" + strings.ToLower(p.pat) + "-suffix"); got == "" {
				t.Fatalf("inferRegion missed lowercase pattern %q for rule %s", p.pat, r.code)
			}
		}
	}
}

func TestValidateSingBox112Config_ParityAndAdversarial(t *testing.T) {
	t.Parallel()

	buildLargeValid := func(n int, withDup bool) []byte {
		obs := make([]map[string]any, 0, n+1)
		for i := 0; i < n; i++ {
			tag := fmt.Sprintf("n-%03d", i)
			ob := map[string]any{"type": "trojan", "tag": tag}
			if i == 0 {
				ob["detour"] = fmt.Sprintf("n-%03d", n-1)
			}
			obs = append(obs, ob)
		}
		if withDup {
			obs = append(obs, map[string]any{"type": "direct", "tag": fmt.Sprintf("n-%03d", n-1)})
		}
		b, _ := json.Marshal(map[string]any{"outbounds": obs})
		return b
	}

	cases := []struct {
		name            string
		raw             string
		expectMobileMTU bool
	}{
		{"valid_bench_50_mobile", string(buildBenchSingBoxConfig(50)), true},
		{"valid_bench_50_desktop", string(buildBenchSingBoxConfig(50)), false},
		{"valid_120_overflow_forward_detour", string(buildLargeValid(120, false)), false},
		{"invalid_120_overflow_duplicate_tag", string(buildLargeValid(120, true)), false},

		{
			"priority_direct_detour_before_empty_outbounds",
			`{"outbounds":[],"route":{"detour":"direct"}}`,
			false,
		},
		{
			"priority_ext_ui_direct_before_deprecated_block",
			`{"outbounds":[{"type":"block","tag":"b"}],"experimental":{"clash_api":{"external_ui_download_detour":"DIRECT"}}}`,
			false,
		},
		{
			"priority_direct_detour_before_duplicate_tag",
			`{"outbounds":[{"type":"trojan","tag":"a","detour":"  Direct  "},{"type":"trojan","tag":"a"}]}`,
			false,
		},
		{
			"priority_top_level_direct_detour",
			`{"detour":"direct","outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},

		{
			"dup_detour_overwritten_to_valid",
			`{"outbounds":[{"type":"trojan","tag":"a","detour":"direct","detour":"Proxy"},{"type":"selector","tag":"Proxy","outbounds":["a"]}]}`,
			false,
		},
		{
			"dup_detour_overwritten_to_direct",
			`{"outbounds":[{"type":"trojan","tag":"a","detour":"Proxy","detour":"direct"},{"type":"selector","tag":"Proxy","outbounds":["a"]}]}`,
			false,
		},
		{
			"dup_detour_overwritten_to_null",
			`{"outbounds":[{"type":"trojan","tag":"a","detour":"direct","detour":null}]}`,
			false,
		},
		{
			"dup_parent_key_shadows_nested_direct_detour",
			`{"x":{"detour":"direct"},"x":{},"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"dup_top_outbounds_last_empty",
			`{"outbounds":[{"type":"direct","tag":"d"}],"outbounds":[]}`,
			false,
		},
		{
			"dup_top_outbounds_last_valid",
			`{"outbounds":[],"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"dup_tag_overwritten_empty",
			`{"outbounds":[{"type":"direct","tag":"a","tag":""}]}`,
			false,
		},
		{
			"dup_selector_outbounds_overwritten_empty",
			`{"outbounds":[{"type":"selector","tag":"s","outbounds":["a"],"outbounds":[]},{"type":"direct","tag":"a"}]}`,
			false,
		},
		{
			"dup_mtu_overwritten_invalid",
			`{"inbounds":[{"type":"tun","mtu":1400,"mtu":900}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"dup_mtu_overwritten_valid",
			`{"inbounds":[{"type":"tun","mtu":900,"mtu":1400}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},

		{
			"escaped_detour_key_and_value",
			`{"outbounds":[{"type":"direct","tag":"d"}],"route":{"\u0064etour":"dir\u0065ct"}}`,
			false,
		},
		{
			"escaped_dns_address_key_with_null",
			`{"dns":{"servers":[{"\u0061ddress":null}]},"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"unicode_kelvin_block_outbound",
			`{"outbounds":[{"type":"bloc\u212a","tag":"d"}]}`,
			false,
		},

		{
			"dns_server_address_null",
			`{"dns":{"servers":[{"tag":"s","address":null}]},"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"dns_server_address_empty_string",
			`{"dns":{"servers":[{"tag":"s","address":""}]},"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"dns_server_valid_typed",
			`{"dns":{"servers":[{"tag":"s","type":"https","server":"1.1.1.1"}]},"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},

		{
			"mobile_mtu_float_1400_0",
			`{"inbounds":[{"type":"tun","mtu":1400.0}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_float_1400_9",
			`{"inbounds":[{"type":"tun","mtu":1400.9}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_sci_1_4e3",
			`{"inbounds":[{"type":"tun","mtu":1.4e3}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_string_1400",
			`{"inbounds":[{"type":"TUN","mtu":"1400"}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_string_padded_1280",
			`{"inbounds":[{"type":"tun","mtu":" 1280 "}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_string_float_invalid",
			`{"inbounds":[{"type":"tun","mtu":"1400.0"}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_1279_invalid",
			`{"inbounds":[{"type":"tun","mtu":1279}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_1501_invalid",
			`{"inbounds":[{"type":"tun","mtu":1501}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_missing_invalid",
			`{"inbounds":[{"type":"tun"}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},
		{
			"mobile_mtu_missing_ok_when_desktop",
			`{"inbounds":[{"type":"tun"}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			false,
		},
		{
			"mobile_inbound_type_with_spaces_not_tun",
			`{"inbounds":[{"type":" tun ","mtu":0}],"outbounds":[{"type":"direct","tag":"d"}]}`,
			true,
		},

		{
			"untrimmed_tag_in_unknown_detour_error",
			`{"outbounds":[{"type":"trojan","tag":"  my-node  ","detour":"ghost"}]}`,
			false,
		},
		{
			"trimmed_tag_matches_detour",
			`{"outbounds":[{"type":"direct","tag":" relay-a "},{"type":"trojan","tag":"exit-b","detour":"relay-a"}]}`,
			false,
		},

		{
			"non_string_tag_number",
			`{"outbounds":[{"type":"direct","tag":123}]}`,
			false,
		},
		{
			"non_string_detour_number_unknown",
			`{"outbounds":[{"type":"direct","tag":"a","detour":123}]}`,
			false,
		},

		{"empty_input", ``, false},
		{"top_level_null", `null`, false},
		{"top_level_array", `[]`, false},
		{"top_level_string", `"hello"`, false},
		{"empty_object", `{}`, false},
		{"trailing_garbage", `{"outbounds":[{"type":"direct","tag":"d"}]} extra`, false},
		{"trailing_comma", `{"outbounds":[{"type":"direct","tag":"d"},]}`, false},
		{"control_char_in_string", "{\"outbounds\":[{\"type\":\"direct\",\"tag\":\"a\x01b\"}]}", false},
		{"bad_unicode_escape", `{"outbounds":[{"type":"direct","tag":"\u123g"}]}`, false},
		{"leading_zero_number", `{"x":01,"outbounds":[{"type":"direct","tag":"d"}]}`, false},
		{"overflow_float_number", `{"x":1e400,"outbounds":[{"type":"direct","tag":"d"}]}`, false},
		{"outbound_not_object", `{"outbounds":["bad"]}`, false},
		{"deprecated_dns_outbound", `{"outbounds":[{"type":"dns","tag":"dns-out"}]}`, false},
		{"empty_urltest_outbound", `{"outbounds":[{"type":"urltest","tag":"auto","outbounds":[]}]}`, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateSingBox112Config([]byte(tc.raw), tc.expectMobileMTU)
			want := validateSingBox112ConfigSlow([]byte(tc.raw), tc.expectMobileMTU)
			if (got == nil) != (want == nil) {
				t.Fatalf("parity mismatch: got=%v, want=%v", got, want)
			}
			if got != nil && got.Error() != want.Error() {
				t.Fatalf("error message mismatch:\n  got:  %q\n  want: %q", got.Error(), want.Error())
			}
		})
	}
}
