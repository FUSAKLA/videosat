package db

import (
	"errors"
	"fmt"
)

var ErrNotFound = errors.New("record not found")

// Existing describes the record the URL collides with.
type Existing struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"` // film, series, video or episode
	Name    string `json:"name"`
	TitleID int64  `json:"title_id"`
}

type DuplicateError struct{ Existing Existing }

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("odkaz už v katalogu je: %s", e.Existing.Name)
}

type InUseError struct{ UsedBy []string }

func (e *InUseError) Error() string { return "soubor je používán" }

type Conflict struct {
	Index    int      `json:"index"`
	Existing Existing `json:"existing"`
}

type RowError struct {
	Index   int    `json:"index"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// BulkError carries the result of a failed bulk insert (nothing was written).
type BulkError struct {
	Conflicts []Conflict `json:"conflicts"`
	Errors    []RowError `json:"errors"`
}

func (e *BulkError) Error() string { return "hromadné vložení se nezdařilo" }
