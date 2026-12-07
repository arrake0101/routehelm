package probe

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSpeedtestV2_SkkMoeStatisticalFormulas(t *testing.T) {
	// 1. Median & Mean Absolute Delta (Jitter)
	pings := []float64{30, 32, 31, 35, 31, 90, 31, 32} // one 90ms spike should not distort median
	med := CalcMedian(pings)
	if math.Abs(med-31.5) > 1e-6 {
		t.Fatalf("CalcMedian = %.3f, want 31.5", med)
	}
	// Deltas: |32-30|=2, |31-32|=1, |35-31|=4, |31-35|=4, |90-31|=59, |31-90|=59, |32-31|=1 -> sum=130 / 7 = 18.5714
	jitter := CalcMeanAbsDelta(pings)
	if math.Abs(jitter-(130.0/7.0)) > 1e-4 {
		t.Fatalf("CalcMeanAbsDelta = %.4f, want %.4f", jitter, 130.0/7.0)
	}

	// 2. Asymmetric Trimmed Mean (-20% low, -10% high) on 10 samples
	samples10 := []float64{5, 10, 100, 102, 104, 106, 108, 110, 112, 999}
	// drop floor(10*0.2)=2 lowest (5, 10), drop floor(10*0.1)=1 highest (999)
	// remaining 7 samples: 100..112 -> avg = 106.0
	trimmed := CalcTrimmedMean(samples10, 0.20, 0.10)
	if math.Abs(trimmed-106.0) > 1e-6 {
		t.Fatalf("CalcTrimmedMean(-20%%, -10%%) = %.3f, want 106.0", trimmed)
	}

	// 3. Sustained Throughput discards first 15 warmup samples (1.5s slow-start)
	var series []float64
	for i := 0; i < 15; i++ {
		series = append(series, 2.0) // slow-start ramp 2 Mbps (MUST be discarded!)
	}
	for i := 0; i < 50; i++ {
		series = append(series, 250.0) // steady-state 250 Mbps
	}
	sustained := CalcSustainedThroughputMbps(series, 15, 50)
	if math.Abs(sustained-250.0) > 1e-6 {
		t.Fatalf("CalcSustainedThroughputMbps = %.3f, want 250.0 (warmup discarded)", sustained)
	}

	// 4. Adaptive Early-Stop: requires >= 70 samples AND 20 consecutive < ±4% 3s estimates
	stableHist := make([]float64, 22)
	for i := range stableHist {
		stableHist[i] = 240.0 + float64(i%3)*1.5 // within < 1.3% band
	}
	if ShouldEarlyStopBandwidth(65, stableHist, 70, 20, 0.04) {
		t.Fatalf("expected ShouldEarlyStopBandwidth=false before 70 samples (7.0s)")
	}
	if !ShouldEarlyStopBandwidth(72, stableHist, 70, 20, 0.04) {
		t.Fatalf("expected ShouldEarlyStopBandwidth=true at 72 samples with <±4%% stability")
	}
	volatileHist := append([]float64(nil), stableHist...)
	volatileHist[15] = 170.0 // > 4% dip inside trailing 20-tick hold window
	if ShouldEarlyStopBandwidth(80, volatileHist, 70, 20, 0.04) {
		t.Fatalf("expected ShouldEarlyStopBandwidth=false when trailing 2s fluctuates > ±4%%")
	}
}

func TestRunSpeedtestHTTPBenchmark_WarmupIsolationAndSingleStream(t *testing.T) {
	var headCalls atomic.Int32
	var activeDownConns atomic.Int32
	var maxDownConns atomic.Int32
	var uploadBytes atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__ping":
			n := headCalls.Add(1)
			if n == 1 {
				// Simulate slower cold handshake/warmup HEAD #0
				time.Sleep(18 * time.Millisecond)
			} else {
				time.Sleep(2 * time.Millisecond)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/__down":
			cur := activeDownConns.Add(1)
			for {
				prev := maxDownConns.Load()
				if cur <= prev || maxDownConns.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer activeDownConns.Add(-1)

			w.Header().Set("Content-Type", "application/octet-stream")
			chunk := make([]byte, 32*1024)
			for i := 0; i < 24; i++ {
				if r.Context().Err() != nil {
					return
				}
				_, _ = w.Write(chunk)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				time.Sleep(3 * time.Millisecond)
			}
		case "/__up":
			n, _ := io.Copy(io.Discard, r.Body)
			uploadBytes.Add(n)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	endpoints := SpeedtestTargetEndpoints{
		Group:   SpeedtestTargetCloudflare,
		PingURL: srv.URL + "/__ping",
		DownloadURL: func(chunkBytes int64) string {
			return fmt.Sprintf("%s/__down?bytes=%d", srv.URL, chunkBytes)
		},
		UploadURL: srv.URL + "/__up",
	}

	fastTimings := SpeedtestEngineTimings{
		PingCount:           12,
		PingCadence:         4 * time.Millisecond,
		PingTimeout:         500 * time.Millisecond,
		SampleInterval:      12 * time.Millisecond,
		WarmupSamples:       3,
		ReportWindowSamples: 10,
		StableWindowSamples: 6,
		StableHoldSamples:   5,
		StableBandRatio:     0.15,
		MinBandwidthSamples: 10,
		MaxBandwidthSamples: 18,
		LoadedPingCadence:   25 * time.Millisecond,
		MaxLoadedPings:      8,
	}

	var phases []string
	res, err := RunSpeedtestHTTPBenchmark(context.Background(), nil, endpoints, SpeedtestV2Request{
		JobID:         "job-unit-1",
		NodeID:        "node-hk-1",
		NodeName:      "HK-CN2-01",
		Mode:          "", // empty -> MUST default to Single!
		UploadEnabled: true,
		Timings:       &fastTimings,
		OnProgress: func(ev SpeedtestV2Progress) {
			if len(phases) == 0 || phases[len(phases)-1] != ev.Phase {
				phases = append(phases, ev.Phase)
			}
		},
	}, "eth0", "192.168.1.10")
	if err != nil {
		t.Fatalf("RunSpeedtestHTTPBenchmark failed: %v", err)
	}
	if !res.Reachable {
		t.Fatalf("expected Reachable=true, got error=%q", res.Error)
	}
	if res.Mode != SpeedtestModeSingle {
		t.Fatalf("expected default mode %q, got %q", SpeedtestModeSingle, res.Mode)
	}
	if len(res.Pings) != fastTimings.PingCount {
		t.Fatalf("expected %d steady-state pings (excluding warmup HEAD #0), got %d", fastTimings.PingCount, len(res.Pings))
	}
	if res.ColdTTFBMs < 10 {
		t.Fatalf("expected ColdTTFBMs >= 10ms from warmup HEAD #0, got %dms", res.ColdTTFBMs)
	}
	if maxDownConns.Load() > 1 {
		t.Fatalf("Single mode violated MaxConnsPerHost=1: observed %d concurrent download streams", maxDownConns.Load())
	}
	if res.SustainedDownMbps <= 0 {
		t.Fatalf("expected SustainedDownMbps > 0, got %.2f", res.SustainedDownMbps)
	}
	if res.SustainedUpMbps <= 0 || uploadBytes.Load() == 0 {
		t.Fatalf("expected SustainedUpMbps > 0 and uploaded bytes > 0, got %.2f Mbps / %d bytes", res.SustainedUpMbps, uploadBytes.Load())
	}
}
