package filters

import "testing"

// namedContainer is a minimal FilterableContainer for benchmarks, as testify mocks would
// dominate the measurement.
type namedContainer string

func (c namedContainer) Name() string          { return string(c) }
func (c namedContainer) IsWatchtower() bool    { return false }
func (c namedContainer) Enabled() (bool, bool) { return false, false }
func (c namedContainer) Scope() (string, bool) { return "", false }
func (c namedContainer) ImageName() string     { return "" }

func BenchmarkFilterByNames(b *testing.B) {
	filter := FilterByNames([]string{"web", `db-(primary|replica)`, `cache-\d+`}, NoFilter)
	containers := []namedContainer{"/web", "/db-replica", "/cache-12", "/worker", "/proxy"}

	b.ReportAllocs()
	for b.Loop() {
		for _, c := range containers {
			filter(c)
		}
	}
}
