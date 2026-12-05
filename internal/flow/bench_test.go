package flow

import "testing"

var benchFlowYAML = []byte(`version: 2
name: Bench Multi-Step Inspect
origin: user
description: Read-only benchmark flow
read_only: true
params:
  - name: target_port
    type: number
    default: 443
    required: true
  - name: env_label
    type: string
    default: prod
steps:
  - id: step-1
    name: Check Uptime
    kind: script
    read_only: true
    entry: scripts/01-uptime.sh
  - id: step-2
    name: Check Disk
    kind: script
    read_only: true
    entry: scripts/02-disk.sh
  - id: step-3
    name: Check Memory
    kind: script
    read_only: true
    entry: scripts/03-mem.sh
  - id: step-4
    name: Check Sockets
    kind: script
    read_only: true
    when: "params.target_port > 0"
    entry: scripts/04-sockets.sh
  - id: step-5
    name: Check SingBox
    kind: script
    read_only: true
    entry: scripts/05-singbox.sh
  - id: step-6
    name: Summarize
    kind: script
    read_only: true
    entry: scripts/06-summary.sh
`)

var benchFlowSink int

func BenchmarkParseFlowYAML_6Steps(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		spec, err := ParseFlowYAML(benchFlowYAML)
		if err != nil {
			b.Fatalf("ParseFlowYAML: %v", err)
		}
		if len(spec.Steps) != 6 {
			b.Fatalf("expected 6 steps, got %d", len(spec.Steps))
		}
		benchFlowSink += len(spec.Steps)
	}
}

func BenchmarkEvaluateFlowRisk_6Steps(b *testing.B) {
	spec, err := ParseFlowYAML(benchFlowYAML)
	if err != nil {
		b.Fatalf("ParseFlowYAML: %v", err)
	}
	files := map[string]string{
		"flow.yaml":             string(benchFlowYAML),
		"scripts/01-uptime.sh":  "#!/usr/bin/env bash\nuptime && uname -a\n",
		"scripts/02-disk.sh":    "#!/usr/bin/env bash\ndf -h /\n",
		"scripts/03-mem.sh":     "#!/usr/bin/env bash\nfree -m\n",
		"scripts/04-sockets.sh": "#!/usr/bin/env bash\nss -tlnp | head -n 20\n",
		"scripts/05-singbox.sh": "#!/usr/bin/env bash\nsystemctl status sing-box --no-pager | head -n 20\n",
		"scripts/06-summary.sh": "#!/usr/bin/env bash\necho done\n",
	}
	changed := make([]FileDiff, 0, len(files))
	for _, p := range []string{
		"scripts/01-uptime.sh",
		"scripts/02-disk.sh",
		"scripts/03-mem.sh",
		"scripts/04-sockets.sh",
		"scripts/05-singbox.sh",
		"scripts/06-summary.sh",
	} {
		changed = append(changed, FileDiff{
			Path:   p,
			Status: "added",
			Lines:  []DiffLine{{Kind: "add", NewLine: 1, Text: files[p]}},
		})
	}
	in := RiskEvalInput{
		Slug:       "bench-inspect",
		Spec:       spec,
		LiveDigest: "sha256:bench",
		LiveSnap: TrustSnapshot{
			ReadOnly: true,
			Files:    files,
		},
		Diff: TrustDiffReport{
			ChangedFiles: changed,
		},
		ResolvedHostCount: 3,
		TriggerSource:     "manual",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep := EvaluateFlowRisk(in)
		if rep.RiskTier != "L0" || !rep.VerifiedReadOnly {
			b.Fatalf("unexpected risk report: %+v", rep)
		}
		benchFlowSink += len(rep.RiskTier)
	}
}
