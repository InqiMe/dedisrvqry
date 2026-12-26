// Package markdowntable reads the first table of a Markdown document as plain text, through goldmark's table
// extension.
package markdowntable

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	extast "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/parser"
)

// ErrNoTable reports a document without a table.
var ErrNoTable = errors.New("no table in the Markdown document")

// Table is a Markdown table's header and rows, each cell as plain text. Every row has exactly as many cells as the
// header.
type Table struct {
	Header []string
	Rows   [][]string
}

// Parse returns the first table in source. A link cell gives its text, so "[MA11](…)" reads "MA11".
func Parse(source []byte) (Table, error) {
	doc := parser.New(parser.WithExtensions(extension.NewTableParser())).Parse(source)
	var found *extast.Table
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := n.(*extast.Table); ok && entering {
			found = t
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	if found == nil {
		return Table{}, ErrNoTable
	}
	var table Table
	for child := range found.Children() {
		switch section := child.(type) {
		case *extast.TableHeader:
			table.Header = cells(section, source)
		case *extast.TableBody:
			for row := range section.Children() {
				table.Rows = append(table.Rows, cells(row, source))
			}
		}
	}
	return table, nil
}

// Columns returns the indexes of the named columns, in the order given.
func (t Table) Columns(names ...string) ([]int, error) {
	indexes := make([]int, len(names))
	for i, name := range names {
		j := slices.Index(t.Header, name)
		if j < 0 {
			// The header isn't quoted, because a provider can write one of any length.
			return nil, fmt.Errorf("no column %q in the table's header", name)
		}
		indexes[i] = j
	}
	return indexes, nil
}

func cells(row ast.Node, source []byte) []string {
	var out []string
	for cell := range row.Children() {
		out = append(out, plainText(cell, source))
	}
	return out
}

// plainText joins the text under n: text nodes, the text of links and emphasis, and code spans.
func plainText(n ast.Node, source []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			b.WriteString(n.Value.Value(source))
		case *ast.CodeSpan:
			b.WriteString(n.Value.Value(source))
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}
