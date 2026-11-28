package pages_test

import (
	"strconv"

	"videosat/internal/catalog"
)

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

func catalogQuery() catalog.Query { return catalog.Query{Sort: "name"} }

func catalogQueryPlayed() catalog.Query { return catalog.Query{Sort: "-played"} }

func catalogQueryTag(tag string) catalog.Query {
	return catalog.Query{Sort: "name", Tags: []string{tag}}
}
