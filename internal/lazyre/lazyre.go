package lazyre

import (
	"regexp"
	"sync"
)

// Regexp lazily compiles Pattern on first use via regexp.MustCompile.
// Declaring package-level variables as `lazyre.Regexp{Pattern: "..."}` avoids
// compiling regular expressions during package init() while preserving thread
// safety and near-zero steady-state overhead (single atomic load).
type Regexp struct {
	Pattern string
	once    sync.Once
	re      *regexp.Regexp
}

// Get returns the compiled *regexp.Regexp, compiling it once on first call.
func (r *Regexp) Get() *regexp.Regexp {
	r.once.Do(func() {
		r.re = regexp.MustCompile(r.Pattern)
	})
	return r.re
}

func (r *Regexp) Match(b []byte) bool                                       { return r.Get().Match(b) }
func (r *Regexp) MatchString(s string) bool                                 { return r.Get().MatchString(s) }
func (r *Regexp) Find(b []byte) []byte                                      { return r.Get().Find(b) }
func (r *Regexp) FindIndex(b []byte) []int                                  { return r.Get().FindIndex(b) }
func (r *Regexp) FindSubmatch(b []byte) [][]byte                            { return r.Get().FindSubmatch(b) }
func (r *Regexp) FindSubmatchIndex(b []byte) []int                          { return r.Get().FindSubmatchIndex(b) }
func (r *Regexp) FindAll(b []byte, n int) [][]byte                          { return r.Get().FindAll(b, n) }
func (r *Regexp) FindAllIndex(b []byte, n int) [][]int                      { return r.Get().FindAllIndex(b, n) }
func (r *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte                { return r.Get().FindAllSubmatch(b, n) }
func (r *Regexp) FindAllSubmatchIndex(b []byte, n int) [][]int              { return r.Get().FindAllSubmatchIndex(b, n) }
func (r *Regexp) FindString(s string) string                                { return r.Get().FindString(s) }
func (r *Regexp) FindStringIndex(s string) []int                            { return r.Get().FindStringIndex(s) }
func (r *Regexp) FindStringSubmatch(s string) []string                      { return r.Get().FindStringSubmatch(s) }
func (r *Regexp) FindStringSubmatchIndex(s string) []int                    { return r.Get().FindStringSubmatchIndex(s) }
func (r *Regexp) FindAllString(s string, n int) []string                    { return r.Get().FindAllString(s, n) }
func (r *Regexp) FindAllStringIndex(s string, n int) [][]int                { return r.Get().FindAllStringIndex(s, n) }
func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string          { return r.Get().FindAllStringSubmatch(s, n) }
func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int        { return r.Get().FindAllStringSubmatchIndex(s, n) }
func (r *Regexp) ReplaceAll(src, repl []byte) []byte                        { return r.Get().ReplaceAll(src, repl) }
func (r *Regexp) ReplaceAllLiteral(src, repl []byte) []byte                 { return r.Get().ReplaceAllLiteral(src, repl) }
func (r *Regexp) ReplaceAllFunc(src []byte, repl func([]byte) []byte) []byte { return r.Get().ReplaceAllFunc(src, repl) }
func (r *Regexp) ReplaceAllString(src, repl string) string                  { return r.Get().ReplaceAllString(src, repl) }
func (r *Regexp) ReplaceAllLiteralString(src, repl string) string           { return r.Get().ReplaceAllLiteralString(src, repl) }
func (r *Regexp) ReplaceAllStringFunc(src string, repl func(string) string) string {
	return r.Get().ReplaceAllStringFunc(src, repl)
}
func (r *Regexp) Split(s string, n int) []string { return r.Get().Split(s, n) }
func (r *Regexp) String() string                 { return r.Pattern }
func (r *Regexp) NumSubexp() int                 { return r.Get().NumSubexp() }
