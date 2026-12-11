package request

import (
	"encoding/json"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// orderData is the data the edits below are made to: written with spaces, a
// trailing zero, an id past what a float holds, an escaped key and two
// fields of one name, none of which an edit elsewhere may change but
// for the spaces, which no body is sent with.
const orderData = `{ "customer": {"name": "Ada", "n\u0061me2": 1.50, "id": 9007199254740993123},
  "items": [ {"sku": "A", "qty": 1.0}, {"sku": "B", "qty": 2} ],
  "note": null, "dup": 1, "dup": 2 }`

func edits(specs ...string) []Edit {
	var list []Edit
	for i := 0; i < len(specs); i += 2 {
		list = append(list, Edit{Op: specs[i], Spec: specs[i+1]})
	}
	return list
}

func TestAnEditChangesTheDataForOneRequest(t *testing.T) {
	root := tree(t, map[string]string{"a.html": "<p>", "d.json": orderData})
	rest := `"items":[{"sku":"A","qty":1.0},{"sku":"B","qty":2}],"note":null,"dup":1,"dup":2}`
	customer := `"customer":{"name":"Ada","n\u0061me2":1.50,"id":9007199254740993123},`
	cases := []struct {
		name  string
		edits []Edit
		want  string
	}{
		{"text needs no quotes", edits(EditSet, "customer.name=Grace Hopper"),
			`{"customer":{"name":"Grace Hopper","n\u0061me2":1.50,"id":9007199254740993123},` + rest},
		{"what reads as JSON is JSON, as it was typed", edits(EditSet, "customer.name=1.50", EditSet, "note=[1, 2]", EditSet, `dup="3"`),
			`{"customer":{"name":1.50,"n\u0061me2":1.50,"id":9007199254740993123},"items":[{"sku":"A","qty":1.0},{"sku":"B","qty":2}],"note":[1,2],"dup":1,"dup":"3"}`},
		{"a number no JSON has is text", edits(EditSet, "note=007", EditSet, "dup="),
			`{` + customer + `"items":[{"sku":"A","qty":1.0},{"sku":"B","qty":2}],"note":"007","dup":1,"dup":""}`},
		{"a key is found by its name, and kept as written", edits(EditSet, "customer.name2=null"),
			`{"customer":{"name":"Ada","n\u0061me2":null,"id":9007199254740993123},` + rest},
		{"a new field goes last, and its objects are made", edits(EditSet, "customer.address.city=York"),
			`{"customer":{"name":"Ada","n\u0061me2":1.50,"id":9007199254740993123,"address":{"city":"York"}},` + rest},
		{"a row by its place, either way of writing it", edits(EditSet, "items.0.qty=3", EditSet, "items[1].sku=C"),
			`{` + customer + `"items":[{"sku":"A","qty":3},{"sku":"C","qty":2}],"note":null,"dup":1,"dup":2}`},
		{"the place after the last adds a row", edits(EditSet, `items.2={"sku":"Z"}`),
			`{` + customer + `"items":[{"sku":"A","qty":1.0},{"sku":"B","qty":2},{"sku":"Z"}],"note":null,"dup":1,"dup":2}`},
		{"unset takes a field out, every one of its name", edits(EditUnset, "customer.name", EditUnset, "dup", EditUnset, "items.0"),
			`{"customer":{"n\u0061me2":1.50,"id":9007199254740993123},"items":[{"sku":"B","qty":2}],"note":null}`},
		{"repeat makes a list longer by its rows in turn", edits(EditRepeat, "items=5"),
			`{` + customer + `"items":[{"sku":"A","qty":1.0},{"sku":"B","qty":2},{"sku":"A","qty":1.0},{"sku":"B","qty":2},{"sku":"A","qty":1.0}],"note":null,"dup":1,"dup":2}`},
		{"or shorter, to none", edits(EditRepeat, "items=1", EditRepeat, "items=0"),
			`{` + customer + `"items":[],"note":null,"dup":1,"dup":2}`},
		{"in the order given", edits(EditUnset, "note", EditSet, "note=1", EditSet, "note.a=2"), ""},
	}
	for _, c := range cases {
		body, e := build(t, root, "", "a.html", Options{Data: "d.json", Edits: c.edits})
		if c.want == "" {
			if e == nil || e.Detail != "--set note.a=2: note is a number, which has no fields" {
				t.Errorf("%s: %+v", c.name, e)
			}
			continue
		}
		if e != nil {
			t.Errorf("%s: %s", c.name, e)
			continue
		}
		if got := string(body.JSON()); got != `{"html":"<p>","data":`+c.want+`}` {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Every shape's data takes an edit: a directory's data.json, a whole
// request's `data`, parts held in memory, and no data at all, where --set
// makes the object that makes the document a template.
func TestAnEditGoesOverWhereverTheDataCameFrom(t *testing.T) {
	root := tree(t, map[string]string{
		"a.html": "<p>", "t/template.html": "<p>", "t/data.json": `{"a": 1}`,
		"r.json": `{"html": "<p>", "data": {"a": 1}}`, "bad.json": `{"html": "<p>", "data": [1]}`,
	})
	set := edits(EditSet, "b=2")
	for input, want := range map[string]string{
		"t": `{"html":"<p>","data":{"a":1,"b":2}}`, "r.json": `{"html":"<p>","data":{"a":1,"b":2}}`, "a.html": `{"html":"<p>","data":{"b":2}}`,
	} {
		if got := string(mustBuild(t, root, "", input, Options{Edits: set}).JSON()); got != want {
			t.Errorf("%s: %s, want %s", input, got, want)
		}
	}
	over := map[string]json.RawMessage{"data": json.RawMessage(`{"c": 3}`)}
	if got := string(mustBuild(t, root, "", "t", Options{Over: over, Edits: set}).JSON()); got != `{"html":"<p>","data":{"c":3,"b":2}}` {
		t.Errorf("over parts in memory: %s", got)
	}
	if _, e := build(t, root, "", "bad.json", Options{Edits: set}); e == nil || e.Exit != exitcode.Usage ||
		e.Detail != "--set changes the data, and the request's `data` is not a JSON object" {
		t.Errorf("data that is a list: %+v", e)
	}
	// With none asked for, a body is what it was: no data is made.
	if got := string(mustBuild(t, root, "", "a.html", Options{}).JSON()); got != `{"html":"<p>"}` {
		t.Errorf("no edits: %s", got)
	}
}

func TestAnEditThatCannotBeMadeIsUsage(t *testing.T) {
	root := tree(t, map[string]string{"a.html": "<p>", "d.json": orderData})
	for _, c := range []struct{ op, spec, want string }{
		{EditSet, "customer.name", "it takes PATH=VALUE, as customer.name=Ada or items.0.quantity=3"},
		{EditSet, "=1", "the path is a field's name, with a dot before each field inside it and a list's place from 0, as items.0.price"},
		{EditSet, "a..b=1", "the path is a field's name, with a dot before each field inside it and a list's place from 0, as items.0.price"},
		{EditUnset, "", "the path is a field's name, with a dot before each field inside it and a list's place from 0, as items.0.price"},
		{EditUnset, "custmer.name", "the data has no custmer; did you mean `customer`?"},
		{EditUnset, "customer.nme", "the data has no customer.nme; did you mean `customer.name`?"},
		{EditUnset, "customer.postcode", "the data has no customer.postcode"},
		{EditUnset, "items.2", "items has 2 rows, items.0 to items.1, and no items.2"},
		{EditSet, "items.3.sku=A", "items has 2 rows, items.0 to items.1, and no items.3"},
		{EditSet, "items.first.sku=A", "items is a list, and first is not a place in one: its first row is items.0"},
		{EditSet, "customer.name.first=A", "customer.name is a string, which has no fields"},
		{EditSet, "rows.0.sku=A", "the data has no rows, and a list is not made a row at a time: set it whole, as rows=[...]"},
		{EditRepeat, "items", "it takes PATH=N, the list and how many rows to make it, as items=60"},
		{EditRepeat, "items=many", "it takes PATH=N, the list and how many rows to make it, as items=60"},
		{EditRepeat, "items=-1", "it takes PATH=N, the list and how many rows to make it, as items=60"},
		{EditRepeat, "items=100001", "100000 rows is the most it makes"},
		{EditRepeat, "customer=3", "customer is an object, and only a list has rows to repeat"},
		{EditRepeat, "rows=3", "the data has no rows"},
	} {
		_, e := build(t, root, "", "a.html", Options{Data: "d.json", Edits: edits(c.op, c.spec)})
		want := "--" + c.op + " " + c.spec + ": " + c.want
		if e == nil || e.Exit != exitcode.Usage || e.Code != report.CodeUsage || e.Detail != want {
			t.Errorf("--%s %s:\n got %+v\nwant %q", c.op, c.spec, e, want)
		}
	}
	if _, e := build(t, root, "", "a.html", Options{Data: "d.json", Edits: edits(EditSet, "note=\xff")}); e == nil ||
		e.Exit != exitcode.Usage || e.Detail != "--set was given bytes that are not UTF-8 text" {
		t.Errorf("bytes that are not text: %+v", e)
	}
	empty := tree(t, map[string]string{"a.html": "<p>", "d.json": `{"items": []}`})
	if _, e := build(t, empty, "", "a.html", Options{Data: "d.json", Edits: edits(EditRepeat, "items=3")}); e == nil ||
		e.Detail != "--repeat items=3: items is an empty list: there is no row to repeat" {
		t.Errorf("an empty list: %+v", e)
	}
}
