package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/skosovsky/toolsy"
)

// CatalogKey is supplied by the authenticated host. Snapshot is the view ID.
type CatalogKey struct {
	Source, Role, Revision, Snapshot string
	Generation                       uint64
}

// Access separates disclosure from the tools permitted on the current step.
type Access struct {
	Key        CatalogKey
	Show, Step []string
}

// Schema is the example host's wire projection.
type Schema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Budget counts names and the complete request as priced by a trusted host.
type Budget struct {
	Count, Bytes int
	Cost         func([]Schema) (int, error)
}

// Hit contains no query text, snippets or parameter values.
type Hit struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Selection includes pins in Names only. Limited signals an omitted match.
type Selection struct {
	Names   []string `json:"Names"`
	Hits    []Hit    `json:"Hits"`
	Limited bool     `json:"Limited"`
}

// Strategy is selected explicitly by the application.
type Strategy string

const (
	Full  Strategy = "full"
	Tags  Strategy = "tags"
	Local Strategy = "local"
)

var (
	// ErrUnavailable deliberately hides whether a tool or a grant exists.
	ErrUnavailable = errors.New("catalog unavailable")
	// ErrBudget means even the required projection cannot be sent.
	ErrBudget = errors.New("catalog budget exceeded")
)

type terms map[string]bool

func words(text string) terms {
	out := make(terms)
	for _, term := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out[term] = true
	}
	return out
}

type entry struct {
	name                          string
	tags, description, parameters terms
}

func literalNames(query string) terms {
	names := terms{strings.TrimSpace(query): true}
	for _, token := range strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' && r != '-'
	}) {
		names[token] = true
	}
	return names
}

func indexEntry(m toolsy.ToolManifest) (entry, error) {
	params := make(terms)
	encoded, err := json.Marshal(m.Parameters["properties"])
	if err != nil {
		return entry{}, ErrUnavailable
	}
	var properties map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &properties); err != nil {
		return entry{}, ErrUnavailable
	}
	for k := range properties {
		for term := range words(k) {
			params[term] = true
		}
	}
	return entry{
		name:        m.Name,
		tags:        words(strings.Join(m.Tags, " ")),
		description: words(m.Description),
		parameters:  params,
	}, nil
}

// Catalog is a per-principal host example. Discard it on any invalidation.
type Catalog struct {
	key     CatalogKey
	load    func(context.Context) (Access, error)
	source  toolsy.ManifestSet
	names   []string
	entries []entry
}

func canonical(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return slices.Compact(out)
}

// NewCatalog binds the index to exactly one explicit view. Only the host
// supplies load. Never use request parameters to reconstruct current access.
func NewCatalog(
	ctx context.Context,
	view *toolsy.RegistryView,
	key CatalogKey,
	load func(context.Context) (Access, error),
) (*Catalog, error) {
	if view == nil || load == nil || key.Source == "" || key.Generation == 0 || key.Revision == "" || key.Role == "" ||
		key.Snapshot == "" ||
		key.Snapshot != view.Snapshot().ID {
		return nil, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a, err := load(ctx)
	if err != nil || a.Key != key {
		return nil, ErrUnavailable
	}
	ms, err := view.ManifestSet()
	if err != nil {
		return nil, ErrUnavailable
	}
	c := &Catalog{key: key, load: load, source: ms, names: canonical(a.Show), entries: nil}
	for _, name := range ms.Names() {
		if _, ok := slices.BinarySearch(c.names, name); !ok {
			continue
		}
		m, ok := ms.Manifest(name)
		if !ok {
			return nil, ErrUnavailable
		}
		item, indexErr := indexEntry(m)
		if indexErr != nil {
			return nil, indexErr
		}
		c.entries = append(c.entries, item)
	}
	if len(c.entries) != len(c.names) {
		return nil, ErrUnavailable
	}
	if _, err = c.current(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Catalog) current(ctx context.Context) (Access, error) {
	if err := ctx.Err(); err != nil {
		return Access{}, err
	}
	if c == nil || c.load == nil {
		return Access{}, ErrUnavailable
	}
	a, err := c.load(ctx)
	if err != nil || a.Key != c.key || !slices.Equal(c.names, canonical(a.Show)) {
		return Access{}, ErrUnavailable
	}
	if err = ctx.Err(); err != nil {
		return Access{}, err
	}
	return a, nil
}

// Admit is a fresh host decision before calling the original view. A search
// response has no authorization semantics.
func (c *Catalog) Admit(ctx context.Context, name string) error {
	a, err := c.current(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(a.Step, name) || !slices.Contains(c.names, name) {
		return ErrUnavailable
	}
	return nil
}

func (c *Catalog) schema(name string) (Schema, error) {
	if _, ok := slices.BinarySearch(c.names, name); !ok {
		return Schema{}, ErrUnavailable
	}
	m, ok := c.source.Manifest(name)
	if !ok {
		return Schema{}, ErrUnavailable
	}
	return Schema{Name: name, Description: m.Description, InputSchema: m.Parameters}, nil
}

// Schema reads a fresh copy on demand. Check the budget again if the request changes.
func (c *Catalog) Schema(ctx context.Context, name string) (Schema, error) {
	if _, err := c.current(ctx); err != nil {
		return Schema{}, err
	}
	return c.schema(name)
}

type ranked struct {
	hit   Hit
	score int
}

func (e entry) rank(mode Strategy, q, names terms) ranked {
	r := ranked{hit: Hit{Name: e.name, Reason: "full"}, score: 0}
	if mode == Full {
		return r
	}
	const nameWeight, tagWeight, descriptionWeight, parameterWeight = 100, 8, 3, 2
	best := 0
	add := func(weight int, why string) {
		r.score += weight
		if weight > best {
			best = weight
			r.hit.Reason = why
		}
	}
	if mode == Local && names[e.name] {
		add(nameWeight, "name")
	}
	for term := range q {
		if e.tags[term] {
			add(tagWeight, "tag")
		}
		if mode == Local && e.description[term] {
			add(descriptionWeight, "description")
		}
		if mode == Local && e.parameters[term] {
			add(parameterWeight, "parameter")
		}
	}
	return r
}

func (c *Catalog) matches(mode Strategy, query string, pins []string) []ranked {
	q := words(query)
	names := literalNames(query)
	var out []ranked
	for _, e := range c.entries {
		if slices.Contains(pins, e.name) {
			continue
		}
		r := e.rank(mode, q, names)
		if r.score > 0 || mode == Full {
			out = append(out, r)
		}
	}
	// Entries start in ManifestSet.Names order.
	slices.SortStableFunc(out, func(a, b ranked) int { return b.score - a.score })
	return out
}

func (b Budget) fits(s []Schema) (bool, error) {
	if len(s) > b.Count {
		return false, nil
	}
	size, err := b.Cost(s)
	if err != nil || size < 0 {
		return false, ErrUnavailable
	}
	return size <= b.Bytes, nil
}

// Select reserves all pins before ranking. Each trial includes framing and
// history through Budget.Cost. No stale or partial mandatory set is returned.
func (c *Catalog) Select(ctx context.Context, mode Strategy, query string, pins []string, b Budget) (Selection, error) {
	if _, err := c.current(ctx); err != nil {
		return Selection{}, err
	}
	if b.Cost == nil || b.Count < 0 || b.Bytes < 0 || (mode != Full && mode != Tags && mode != Local) {
		return Selection{}, ErrUnavailable
	}
	var out Selection
	schemas := make([]Schema, 0)
	for _, name := range pins {
		if slices.Contains(out.Names, name) {
			continue
		}
		s, err := c.schema(name)
		if err != nil {
			return Selection{}, err
		}
		out.Names = append(out.Names, name)
		schemas = append(schemas, s)
	}
	if err := b.require(schemas); err != nil {
		return Selection{}, err
	}
	if err := c.fill(ctx, mode, query, b, schemas, &out); err != nil {
		return Selection{}, err
	}
	if _, err := c.current(ctx); err != nil {
		return Selection{}, err
	}
	return out, nil
}

func (b Budget) require(s []Schema) error {
	ok, err := b.fits(s)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBudget
	}
	return nil
}

func (c *Catalog) fill(
	ctx context.Context,
	mode Strategy,
	query string,
	b Budget,
	schemas []Schema,
	out *Selection,
) error {
	for _, r := range c.matches(mode, query, out.Names) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if mode != Full && len(out.Hits) == 5 {
			break
		}
		s, err := c.schema(r.hit.Name)
		if err != nil {
			return err
		}
		schemas = append(schemas, s)
		if mode != Full {
			ok, costErr := b.fits(schemas)
			if costErr != nil {
				return costErr
			}
			if !ok {
				schemas = schemas[:len(schemas)-1]
				out.Limited = true
				continue
			}
		}
		out.Names = append(out.Names, s.Name)
		out.Hits = append(out.Hits, r.hit)
	}
	return b.require(schemas)
}
