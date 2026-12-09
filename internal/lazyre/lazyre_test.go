package lazyre

import (
	"sync"
	"testing"
)

func TestRegexpLazyAndConcurrent(t *testing.T) {
	re := Regexp{Pattern: `^foo-(\d+)$`}
	if re.re != nil {
		t.Fatalf("expected nil compiled regexp before first use")
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !re.MatchString("foo-123") {
				t.Errorf("expected match")
			}
			m := re.FindStringSubmatch("foo-42")
			if len(m) != 2 || m[1] != "42" {
				t.Errorf("unexpected submatch: %v", m)
			}
		}()
	}
	wg.Wait()
	if re.re == nil {
		t.Fatalf("expected compiled regexp after use")
	}
}
