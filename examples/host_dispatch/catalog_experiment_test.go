package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
	"github.com/skosovsky/toolsy/testutil"
)

type labelled struct {
	Query   string   `json:"query"`
	Targets []string `json:"targets"`
}

func queries(n int) []labelled {
	rows := []labelled{
		{"покажи отчёт", []string{"report"}},
		{"open source documents", []string{"documents"}},
		{"нужна расшифровка отчёта", []string{"breakdown", "report"}},
		{"breakdown by invoice_id", []string{"breakdown"}},
		{"report breakdown documents", []string{"report", "breakdown", "documents"}},
		{"поиск рецептов", nil}, {"moon phase", nil},
	}
	if n >= 11 {
		rows = append(rows,
			labelled{"подбери слот и отправь заявку", []string{"find_slot", "request_booking"}},
			labelled{"find_slot then request_booking", []string{"find_slot", "request_booking"}},
			labelled{"available appointment", []string{"find_slot"}},
			labelled{"отчёт восток", []string{"east_report"}},
			labelled{"western revenue", []string{"west_report"}},
			labelled{"покажи остатки", []string{"stock"}},
			labelled{"request by patient_id", []string{"request_booking"}},
		)
	}
	if n >= 100 {
		for _, i := range []int{11, 19, 38, 71, 88, n - 2, n - 1} {
			name := fmt.Sprintf("report_%04d", i)
			rows = append(
				rows,
				labelled{"read " + name, []string{name}},
				labelled{fmt.Sprintf("покажи сводку филиала %04d", i), []string{name}},
			)
		}
		rows = append(rows, labelled{"report_0012 и report_0013", []string{"report_0012", "report_0013"}})
	}
	return rows
}

func fixture(name, description, param string, tags ...string) toolsy.Tool {
	field := map[string]any{"type": "string"}
	if param == "date" {
		field["format"] = "date"
	}
	schema := map[string]any{"type": "object", "properties": map[string]any{param: field}, "required": []string{param}}
	return &testutil.MockTool{
		ManifestVal: toolsy.ToolManifest{Name: name, Description: description, Parameters: schema, Tags: tags},
	}
}

func reports(n int) []toolsy.Tool {
	out := make([]toolsy.Tool, n)
	for i := range out {
		out[i] = fixture(fmt.Sprintf("report_%04d", i), "Read the report by date", "date", "сводка", "report")
	}
	return out
}

func actions(n int) []toolsy.Tool {
	tools := reports(n)
	copy(tools, []toolsy.Tool{
		fixture("report", "Read summary", "date", "отчёт", "отчёта", "summary"),
		fixture("breakdown", "Inspect details", "invoice_id", "расшифровка", "details"),
		fixture("documents", "Open source documents", "document_id", "документы", "documents"),
		fixture("find_slot", "Find available appointment", "date", "слот", "appointment"),
		fixture("request_booking", "Submit appointment request", "patient_id", "заявку", "booking"),
		fixture("east_report", "Eastern revenue", "date", "восток"),
		fixture("west_report", "Western revenue", "date", "запад"),
		fixture("stock", "Inventory balance", "warehouse", "остатки"),
		fixture("status", "Check availability", "region", "статус"),
		fixture("stores", "List stores", "city", "склады"),
		fixture("departments", "List departments", "company", "подразделения"),
	})
	return tools
}

func explicitView(t *testing.T, tools []toolsy.Tool) (*toolsy.RegistryView, toolsy.ManifestSet) {
	t.Helper()
	reg, err := toolsy.NewRegistry(tools...)
	require.NoError(t, err)
	allowed := make([]string, 0, len(tools))
	for _, tool := range tools {
		allowed = append(allowed, tool.Manifest().Name)
	}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: allowed, Owner: "fixture"})
	require.NoError(t, err)
	set, err := view.ManifestSet()
	require.NoError(t, err)
	return view, set
}

func projection(t *testing.T, set toolsy.ManifestSet) []recipe.Schema {
	t.Helper()
	var schemas []recipe.Schema
	for _, name := range set.Names() {
		m, ok := set.Manifest(name)
		require.True(t, ok)
		schemas = append(schemas, recipe.Schema{Name: name, Description: m.Description, InputSchema: m.Parameters})
	}
	return schemas
}

func TestAdoptionBytes(t *testing.T) {
	for n, want := range map[int]int{15: 2566, 100: 17101, 1000: 171001} {
		// Arrange.
		tools := reports(n)
		_, set := explicitView(t, tools)
		_, descriptor := explicitView(t, []toolsy.Tool{fixture("tool_search", "Find matching reports", "query")})
		all := projection(t, set)
		first := append(slices.Clone(all[:5]), projection(t, descriptor)...)
		second := append(slices.Clone(first), all[5:10]...)
		// Act.
		sizes := []int{}
		for _, request := range [][]recipe.Schema{all, first, second} {
			data, err := json.Marshal(request)
			require.NoError(t, err)
			sizes = append(sizes, len(data))
		}
		// Assert.
		require.Equal(t, []int{want, 1011, 1866}, sizes)
		t.Log(n, sizes)
	}
}

type sample struct {
	Selection recipe.Selection `json:"Selection"`
	Nanos     int64            `json:"Nanos"`
}

type scenario struct {
	labelled

	Split   string                     `json:"split"`
	Size    int                        `json:"size"`
	Show    []string                   `json:"show"`
	Pins    []string                   `json:"pins"`
	Count   int                        `json:"count"`
	Bytes   int                        `json:"bytes"`
	Samples map[recipe.Strategy]sample `json:"Samples"`
}

type dataset struct {
	Tools []recipe.Schema `json:"Tools"`
	Rows  []scenario      `json:"Rows"`
}

func catalogFixture(t *testing.T, tools []toolsy.Tool) (*recipe.Catalog, toolsy.ManifestSet) {
	t.Helper()
	view, set := explicitView(t, tools)
	access := recipe.Access{
		Key: recipe.CatalogKey{
			Source:     "synthetic",
			Generation: 1,
			Role:       "eval",
			Revision:   "1",
			Snapshot:   view.Snapshot().ID,
		},
		Show: set.Names(),
	}
	index, err := recipe.NewCatalog(
		t.Context(),
		view,
		access.Key,
		func(context.Context) (recipe.Access, error) { return access, nil },
	)
	require.NoError(t, err)
	return index, set
}

func TestCatalogExperiment(t *testing.T) {
	var data []dataset
	for _, n := range []int{3, 11, 13, 15, 100, 1000} {
		// Arrange.
		tools := actions(n)
		index, set := catalogFixture(t, tools)
		slices.Reverse(tools)
		reversed, _ := catalogFixture(t, tools)
		ds := dataset{Tools: projection(t, set)}
		dev := []labelled{{"summary", []string{"report"}}, {"расшифровка", []string{"breakdown"}}}
		// Act and assert per labelled sample.
		for _, row := range dev {
			ds.Rows = append(ds.Rows, measureRow(t, set, index, reversed, "dev", row))
		}
		for _, row := range queries(n) {
			ds.Rows = append(ds.Rows, measureRow(t, set, index, reversed, "eval", row))
		}
		data = append(data, ds)
	}
	if dest := os.Getenv("TOOLSY_CATALOG_DATA"); dest != "" {
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		require.NoError(t, err)
		_, err = file.Write(raw)
		closeErr := file.Close()
		require.NoError(t, err)
		require.NoError(t, closeErr)
	}
}

func measureRow(
	t *testing.T,
	set toolsy.ManifestSet,
	index, reversed *recipe.Catalog,
	split string,
	row labelled,
) scenario {
	t.Helper()
	// Arrange.
	budget := recipe.Budget{
		Count: 1000,
		Bytes: 384 * 1024,
		Cost:  func(s []recipe.Schema) (int, error) { raw, err := json.Marshal(s); return len(raw) + 4096, err },
	}
	names := set.Names()
	for _, name := range row.Targets {
		require.Contains(t, names, name)
	}
	sampleRow := scenario{
		Split:    split,
		Size:     len(names),
		labelled: row,
		Show:     names,
		Pins:     []string{},
		Count:    budget.Count,
		Bytes:    budget.Bytes,
		Samples:  make(map[recipe.Strategy]sample),
	}
	for _, mode := range []recipe.Strategy{recipe.Full, recipe.Tags, recipe.Local} {
		// Act.
		start := time.Now()
		result, err := index.Select(t.Context(), mode, row.Query, nil, budget)
		elapsed := time.Since(start)
		other, secondErr := reversed.Select(t.Context(), mode, row.Query, nil, budget)
		// Assert.
		require.NoError(t, err)
		require.NoError(t, secondErr)
		require.Equal(t, result, other)
		if mode == recipe.Full {
			require.Equal(t, names, result.Names)
		} else {
			require.LessOrEqual(t, len(result.Hits), 5)
			if len(row.Targets) == 0 {
				require.Empty(t, result.Hits)
			}
		}
		sampleRow.Samples[mode] = sample{Selection: result, Nanos: elapsed.Nanoseconds()}
	}
	return sampleRow
}
