package pages_test

import (
	"strconv"

	"katalog/internal/catalog"
)

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

func catalogQuery() catalog.Query { return catalog.Query{Sort: "name"} }

func catalogQueryTag(tag string) catalog.Query {
	return catalog.Query{Sort: "name", Tags: []string{tag}}
}
