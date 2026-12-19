package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/registry"
)

type fakeRows struct {
	cols  []string
	rows  [][]any
	index int
}

func (r *fakeRows) Next() bool {
	if r.index >= len(r.rows) {
		return false
	}
	r.index++
	return true
}
func (r *fakeRows) ColumnNames() []string { return r.cols }
func (r *fakeRows) ScanRow() ([]any, error) {
	return r.rows[r.index-1], nil
}
func (r *fakeRows) Close()     {}
func (r *fakeRows) Err() error { return nil }

type fakeReadDB struct {
	rows registry.Rows
}

func (f *fakeReadDB) Query(context.Context, string, ...any) (registry.Rows, error) {
	return f.rows, nil
}
func (f *fakeReadDB) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (f *fakeReadDB) Ping(context.Context) error                          { return nil }
func (f *fakeReadDB) Close()                                              {}

func TestRunSelectRowCapTruncates(t *testing.T) {
	db := &fakeReadDB{rows: &fakeRows{
		cols: []string{"id", "name"},
		rows: [][]any{{1, "a"}, {2, "b"}, {3, "c"}},
	}}
	result, err := runSelect(context.Background(), db, "fake", 2, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 2 || result.RowCount != 2 || !result.Truncated {
		t.Fatalf("result: %+v", result)
	}
	if result.Rows[0]["name"] != "a" || result.Rows[1]["name"] != "b" {
		t.Fatalf("rows: %+v", result.Rows)
	}
}

func TestRunSelectExactRowCapIsNotTruncated(t *testing.T) {
	db := &fakeReadDB{rows: &fakeRows{
		cols: []string{"id"},
		rows: [][]any{{1}, {2}},
	}}
	result, err := runSelect(context.Background(), db, "fake", 2, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 2 || result.Truncated {
		t.Fatalf("result: %+v", result)
	}
}

func TestRunSelectByteBudgetTruncates(t *testing.T) {
	db := &fakeReadDB{rows: &fakeRows{
		cols: []string{"blob"},
		rows: [][]any{{strings.Repeat("x", maxResultBytes+1)}},
	}}
	result, err := runSelect(context.Background(), db, "fake", 10, "select 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 0 || !result.Truncated || result.RowCount != 0 {
		t.Fatalf("result: %+v", result)
	}
}

func TestRunSelectPropagatesRowError(t *testing.T) {
	db := &fakeReadDB{rows: &errorRows{}}
	if _, err := runSelect(context.Background(), db, "fake", 10, "select 1"); err == nil {
		t.Fatal("expected row error")
	}
}

type errorRows struct{}

func (errorRows) Next() bool              { return false }
func (errorRows) ColumnNames() []string   { return []string{"x"} }
func (errorRows) ScanRow() ([]any, error) { return nil, nil }
func (errorRows) Close()                  {}
func (errorRows) Err() error              { return errors.New("boom") }
