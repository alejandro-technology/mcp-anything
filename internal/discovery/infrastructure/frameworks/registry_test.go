package frameworks_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

type stubAnalyzer struct {
	name   string
	match  bool
	err    error
	calls  atomic.Int32
	onCall func(ctx context.Context, rootDir string)
}

func (s *stubAnalyzer) Name() string { return s.name }

func (s *stubAnalyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	s.calls.Add(1)
	if s.onCall != nil {
		s.onCall(ctx, rootDir)
	}
	return s.match, s.err
}

func (s *stubAnalyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	return nil, nil
}

var _ domain.FrameworkAnalyzer = (*stubAnalyzer)(nil)

func TestRegistry_EmptyReturnsNil(t *testing.T) {
	t.Parallel()
	r := frameworks.NewRegistry()
	got, err := r.Detect(context.Background(), t.TempDir())
	if got != nil || err != nil {
		t.Fatalf("Detect() = (%v, %v), want (nil, nil)", got, err)
	}
	if len(r.Analyzers()) != 0 {
		t.Fatalf("Analyzers() len = %d, want 0", len(r.Analyzers()))
	}
}

func TestRegistry_NilIgnored(t *testing.T) {
	t.Parallel()
	a := &stubAnalyzer{name: "a", match: true}
	r := frameworks.NewRegistry(nil, a, nil)
	r.Register(nil)

	analyzers := r.Analyzers()
	if len(analyzers) != 1 || analyzers[0].Name() != "a" {
		t.Fatalf("Analyzers() = %v, want only analyzer a", analyzers)
	}
	got, err := r.Detect(context.Background(), ".")
	if err != nil || got == nil || got.Name() != "a" {
		t.Fatalf("Detect() = (%v, %v), want analyzer a", got, err)
	}
}

func TestRegistry_DeterministicFirstMatch(t *testing.T) {
	t.Parallel()
	first := &stubAnalyzer{name: "nestjs", match: true}
	second := &stubAnalyzer{name: "django", match: true}
	third := &stubAnalyzer{name: "other", match: false}
	r := frameworks.NewRegistry(first, second, third)

	got, err := r.Detect(context.Background(), ".")
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if got != first {
		t.Fatalf("Detect() = %v, want first analyzer", got.Name())
	}
	if second.calls.Load() != 0 || third.calls.Load() != 0 {
		t.Fatalf("expected short-circuit after first match, calls: %d, %d", second.calls.Load(), third.calls.Load())
	}

	names := []string{}
	for _, a := range r.Analyzers() {
		names = append(names, a.Name())
	}
	want := []string{"nestjs", "django", "other"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("Analyzers() order = %v, want %v", names, want)
		}
	}
}

func TestRegistry_ReplacePreservesOrder(t *testing.T) {
	t.Parallel()
	a := &stubAnalyzer{name: "a", match: false}
	b := &stubAnalyzer{name: "b", match: false}
	c := &stubAnalyzer{name: "c", match: false}
	r := frameworks.NewRegistry(a, b, c)

	replacement := &stubAnalyzer{name: "b", match: true}
	r.Register(replacement)

	analyzers := r.Analyzers()
	if len(analyzers) != 3 {
		t.Fatalf("Analyzers() len = %d, want 3", len(analyzers))
	}
	gotOrder := []string{analyzers[0].Name(), analyzers[1].Name(), analyzers[2].Name()}
	wantOrder := []string{"a", "b", "c"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("Analyzers() order = %v, want %v", gotOrder, wantOrder)
		}
	}
	if analyzers[1] != replacement {
		t.Fatal("expected analyzer b to be replaced in place")
	}

	got, err := r.Detect(context.Background(), ".")
	if err != nil || got != replacement {
		t.Fatalf("Detect() = (%v, %v), want replacement analyzer", got, err)
	}
	if a.calls.Load() != 1 {
		t.Fatalf("a.calls = %d, want 1", a.calls.Load())
	}
	if b.calls.Load() != 0 {
		t.Fatalf("old b should not be called, calls = %d", b.calls.Load())
	}
}

func TestRegistry_ErrorPropagatesAndStops(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("boom")
	failing := &stubAnalyzer{name: "a", err: sentinel}
	after := &stubAnalyzer{name: "b", match: true}
	r := frameworks.NewRegistry(failing, after)

	got, err := r.Detect(context.Background(), ".")
	if got != nil {
		t.Fatalf("Detect() analyzer = %v, want nil", got)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("Detect() err = %v, want %v", err, sentinel)
	}
	if after.calls.Load() != 0 {
		t.Fatalf("expected detection to stop, after.calls = %d", after.calls.Load())
	}
}

func TestRegistry_CanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	a := &stubAnalyzer{name: "a", match: true}
	r := frameworks.NewRegistry(a)

	got, err := r.Detect(ctx, ".")
	if got != nil {
		t.Fatalf("Detect() analyzer = %v, want nil", got)
	}
	if err == nil {
		t.Fatal("Detect() err = nil, want context canceled error")
	}
	if shared.KindOf(err) != shared.KindInternal {
		t.Fatalf("KindOf(err) = %q, want %q", shared.KindOf(err), shared.KindInternal)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("errors.Is(err, context.Canceled) = false; err = %v", err)
	}
	if a.calls.Load() != 0 {
		t.Fatalf("analyzer should not be invoked when context canceled, calls = %d", a.calls.Load())
	}
}

func TestRegistry_DefensiveCopy(t *testing.T) {
	t.Parallel()
	a := &stubAnalyzer{name: "a", match: false}
	b := &stubAnalyzer{name: "b", match: false}
	r := frameworks.NewRegistry(a, b)

	snapshot := r.Analyzers()
	snapshot[0] = &stubAnalyzer{name: "mutated"}
	if r.Analyzers()[0].Name() != "a" {
		t.Fatal("mutating returned slice affected registry")
	}
}

func TestRegistry_ConcurrentRegisterAndDetect(t *testing.T) {
	t.Parallel()
	r := frameworks.NewRegistry(&stubAnalyzer{name: "base", match: true})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			r.Register(&stubAnalyzer{name: "worker-" + string(rune('a'+n)), match: n%2 == 0})
		}(i)
		go func() {
			defer wg.Done()
			_, _ = r.Detect(context.Background(), ".")
			_ = r.Analyzers()
		}()
	}
	wg.Wait()

	if got, err := r.Detect(context.Background(), "."); err != nil || got == nil {
		t.Fatalf("Detect() after concurrent access = (%v, %v)", got, err)
	}
}
