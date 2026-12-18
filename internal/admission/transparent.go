// Package admission identifies native wrappers that do not transform input.
package admission

// Transparent is embedded only by adapters whose UnwrapNext preserves
// argument semantics. An arbitrary ChainUnwrapper does not imply this.
type Transparent struct{}

func (Transparent) transparentAdmission() {}

// Wrapper lets the core count transparent adapters in a single bounded walk.
type Wrapper interface{ transparentAdmission() }
