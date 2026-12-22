// Package sorteralpha is the filter "sorteralpha" of goda-fi.vim, as
// ddu-filter-sorter_alpha: the items by their word.
package sorteralpha

import (
	"context"
	"slices"
	"strings"

	"github.com/Shougo/goda-fi.vim/fi"
	"github.com/Shougo/goda.vim/sdk"
)

type filter struct{}

// New returns the filter.
func New() fi.Filter { return filter{} }

func (filter) Name() string { return "sorteralpha" }

func (filter) Filter(_ context.Context, _ sdk.Host, a fi.FilterArgs) ([]fi.Item, error) {
	// The indexes are sorted, not the items: an item is hundreds of bytes,
	// and sorting moves what it sorts many times.
	order := make([]int, len(a.Items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return strings.Compare(a.Items[x].Word, a.Items[y].Word) })
	out := make([]fi.Item, len(order))
	for i, j := range order {
		out[i] = a.Items[j]
	}
	return out, nil
}
