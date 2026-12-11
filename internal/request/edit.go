package request

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/near"
)

// The three changes an Edit makes.
const (
	// EditSet puts a value at a path: PATH=VALUE.
	EditSet = "set"
	// EditUnset takes what is at a path out: PATH.
	EditUnset = "unset"
	// EditRepeat makes the list at a path so many rows long: PATH=N.
	EditRepeat = "repeat"
)

// Edit is one change to the data for this request alone, as --set, --unset
// or --repeat was typed. It is how a document is tried with other data (a
// field gone, a value of the wrong kind, a list of sixty rows) with no
// second data file written.
type Edit struct {
	// Op is EditSet, EditUnset or EditRepeat.
	Op string
	// Spec is what the option was given.
	Spec string
}

// edits makes each change to the body's data, in the order given. With no
// data there is an empty object to start from, so that --set alone makes a
// document a template. A value no path reaches keeps the bytes it was
// written with, and an object's keys their order.
func (b *builder) edits(list []Edit) error {
	if len(list) == 0 {
		return nil
	}
	raw, ok := b.body.fields["data"]
	if !ok {
		raw = json.RawMessage("{}")
	}
	if kindOf(raw) != "an object" || !json.Valid(raw) {
		return usage("--" + list[0].Op + " changes the data, and the request's `data` is not a JSON object")
	}
	for _, given := range list {
		e, err := readEdit(given)
		if err != nil {
			return err
		}
		if raw, err = e.at(raw, 0); err != nil {
			return err
		}
	}
	b.body.fields["data"] = raw
	return nil
}

// edit is one Edit, read.
type edit struct {
	op, spec string
	// segs is the path's parts: an object's key, or a place in a list
	// from 0.
	segs []string
	// value is what --set puts there, as JSON.
	value json.RawMessage
	// rows is how long --repeat makes the list.
	rows int
}

// maxRows is the longest list --repeat makes: far more rows than any
// plan's pages hold, and few enough that a slip of the hand (items=6e9)
// is refused here and not found by running out of memory.
const maxRows = 100000

// readEdit reads an option's value: the path, and what goes there.
func readEdit(given Edit) (*edit, error) {
	e := &edit{op: given.Op, spec: given.Spec}
	path, value, has := given.Spec, "", false
	if e.op != EditUnset {
		path, value, has = strings.Cut(given.Spec, "=")
	}
	switch {
	case !utf8.ValidString(given.Spec):
		return nil, usage("--" + e.op + " was given bytes that are not UTF-8 text")
	case e.op == EditSet && !has:
		return nil, e.refuse("it takes PATH=VALUE, as customer.name=Ada or items.0.quantity=3")
	case e.op == EditRepeat:
		n, err := strconv.Atoi(value)
		if !has || err != nil || n < 0 {
			return nil, e.refuse("it takes PATH=N, the list and how many rows to make it, as items=60")
		}
		if n > maxRows {
			return nil, e.refuse(fmt.Sprintf("%d rows is the most it makes", maxRows))
		}
		e.rows = n
	case e.op == EditSet:
		// JSON when it reads as JSON (3, null, true, "3", [1, 2]), and
		// text as it was typed otherwise, so that a name needs no quotes.
		if v := strings.TrimSpace(value); v != "" && json.Valid([]byte(v)) {
			e.value = json.RawMessage(v)
		} else {
			e.value = quote(value)
		}
	}
	segs, ok := pathSegments(path)
	if !ok {
		return nil, e.refuse("the path is a field's name, with a dot before each field inside it and a list's place from 0, as items.0.price")
	}
	e.segs = segs
	return e, nil
}

// pathSegments splits a path as a template writes one: customer.name,
// items.0.price or items[0].price.
func pathSegments(path string) ([]string, bool) {
	path = strings.ReplaceAll(strings.ReplaceAll(path, "[", "."), "]", "")
	segs := strings.Split(path, ".")
	for _, s := range segs {
		if s == "" {
			return nil, false
		}
	}
	return segs, true
}

// refuse is a mistake in the option, with the option as it was typed.
func (e *edit) refuse(why string) error {
	return usage("--" + e.op + " " + e.spec + ": " + why)
}

// shown is the path as far as its part i, inclusive.
func (e *edit) shown(i int) string { return strings.Join(e.segs[:i+1], ".") }

// at makes the change under raw, which is what the path's parts before i
// lead to (nil for what --set has still to make), and returns raw with it
// made.
func (e *edit) at(raw json.RawMessage, i int) (json.RawMessage, error) {
	if i == len(e.segs) {
		return e.leaf(raw)
	}
	switch kindOf(raw) {
	case "":
		return e.made(i)
	case "an object":
		return e.inObject(raw, i)
	case "a list":
		return e.inList(raw, i)
	}
	return nil, e.refuse(fmt.Sprintf("%s is %s, which has no fields", e.shown(i-1), kindOf(raw)))
}

// made is what --set makes where the data has nothing: an object for each
// name the path still has, around the value.
func (e *edit) made(i int) (json.RawMessage, error) {
	seg := e.segs[i]
	if _, isPlace := place0(seg); isPlace {
		return nil, e.refuse("the data has no " + e.shown(i-1) + ", and a list is not made a row at a time: set it whole, as " + e.shown(i-1) + "=[...]")
	}
	v, err := e.at(nil, i+1)
	if err != nil {
		return nil, err
	}
	return writeObject([]member{{quote(seg), seg, v}}), nil
}

// inObject makes the change in the object raw, whose field the path's
// part i names.
func (e *edit) inObject(raw json.RawMessage, i int) (json.RawMessage, error) {
	seg, ms := e.segs[i], members(raw)
	at := -1
	for j, m := range ms {
		if m.name == seg {
			at = j // of two fields of one name, the last is the one read
		}
	}
	if at < 0 && e.op != EditSet {
		return nil, e.missing(i, ms)
	}
	if at >= 0 && i == len(e.segs)-1 && e.op == EditUnset {
		kept := ms[:0]
		for _, m := range ms {
			if m.name != seg {
				kept = append(kept, m)
			}
		}
		return writeObject(kept), nil
	}
	var under json.RawMessage
	if at >= 0 {
		under = ms[at].value
	}
	v, err := e.at(under, i+1)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		ms = append(ms, member{quote(seg), seg, v})
	} else {
		ms[at].value = v
	}
	return writeObject(ms), nil
}

// inList makes the change in the list raw, whose row the path's part i
// is the place of.
func (e *edit) inList(raw json.RawMessage, i int) (json.RawMessage, error) {
	seg, rows := e.segs[i], elements(raw)
	n, isPlace := place0(seg)
	where := e.shown(i - 1)
	if !isPlace {
		return nil, e.refuse(fmt.Sprintf("%s is a list, and %s is not a place in one: its first row is %s", where, seg, placeIn(e, i, 0)))
	}
	adds := n == len(rows) && e.op == EditSet
	if n >= len(rows) && !adds {
		return nil, e.refuse(fmt.Sprintf("%s has %s, and no %s", where, countRows(e, i, len(rows)), e.shown(i)))
	}
	if i == len(e.segs)-1 && e.op == EditUnset {
		return writeList(append(rows[:n], rows[n+1:]...)), nil
	}
	var under json.RawMessage
	if !adds {
		under = rows[n]
	}
	v, err := e.at(under, i+1)
	if err != nil {
		return nil, err
	}
	if adds {
		rows = append(rows, v)
	} else {
		rows[n] = v
	}
	return writeList(rows), nil
}

// leaf is what stands at the path's end once the change is made. --unset
// never comes here: what holds the field takes it out.
func (e *edit) leaf(raw json.RawMessage) (json.RawMessage, error) {
	if e.op == EditSet {
		return e.value, nil
	}
	path := e.shown(len(e.segs) - 1)
	if kindOf(raw) != "a list" {
		return nil, e.refuse(fmt.Sprintf("%s is %s, and only a list has rows to repeat", path, kindOf(raw)))
	}
	rows := elements(raw)
	if len(rows) == 0 && e.rows > 0 {
		return nil, e.refuse(path + " is an empty list: there is no row to repeat")
	}
	out := make([]json.RawMessage, e.rows)
	for j := range out {
		out[j] = rows[j%len(rows)]
	}
	return writeList(out), nil
}

// missing is the refusal of a field the data does not have, with the ones
// beside it that it was most likely meant to be.
func (e *edit) missing(i int, ms []member) error {
	names := make([]string, len(ms))
	for j, m := range ms {
		names[j] = m.name
	}
	meant := near.Nearest(e.segs[i], names)
	for j, name := range meant {
		meant[j] = strings.Join(append(append([]string{}, e.segs[:i]...), name), ".")
	}
	return e.refuse("the data has no " + e.shown(i) + near.DidYouMean(meant))
}

// placeIn is the path as far as part i, with place n in place of that
// part.
func placeIn(e *edit, i, n int) string {
	return strings.Join(append(append([]string{}, e.segs[:i]...), strconv.Itoa(n)), ".")
}

// countRows says how many rows a list has and what its places are.
func countRows(e *edit, i, n int) string {
	switch n {
	case 0:
		return "no rows"
	case 1:
		return "1 row, " + placeIn(e, i, 0)
	}
	return fmt.Sprintf("%d rows, %s to %s", n, placeIn(e, i, 0), placeIn(e, i, n-1))
}

// place0 reads a path's part as a place in a list, from 0.
func place0(seg string) (int, bool) {
	if seg == "" || len(seg) > 9 || strings.TrimLeft(seg, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(seg)
	return n, err == nil
}

// member is one field of an object: its key as it was written, quotes and
// all, the name that is, and its value as it was written.
type member struct {
	key   json.RawMessage
	name  string
	value json.RawMessage
}

// members is an object's fields in the order they were written. raw is
// valid JSON and an object: the data was checked when it was read.
func members(raw json.RawMessage) []member {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	var ms []member
	for dec.More() {
		before := dec.InputOffset()
		tok, err := dec.Token()
		name, isName := tok.(string)
		if err != nil || !isName {
			return ms
		}
		// What lies between the last value and this key's end is the
		// comma, space, and the key itself.
		key := bytes.TrimLeft(raw[before:dec.InputOffset()], ", \t\r\n")
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return ms
		}
		ms = append(ms, member{json.RawMessage(key), name, value})
	}
	return ms
}

// elements is a list's rows, each as it was written.
func elements(raw json.RawMessage) []json.RawMessage {
	var rows []json.RawMessage
	_ = json.Unmarshal(raw, &rows)
	return rows
}

func writeObject(ms []member) json.RawMessage {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(m.key)
		out.WriteByte(':')
		out.Write(m.value)
	}
	out.WriteByte('}')
	return out.Bytes()
}

func writeList(rows []json.RawMessage) json.RawMessage {
	var out bytes.Buffer
	out.WriteByte('[')
	for i, row := range rows {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(row)
	}
	out.WriteByte(']')
	return out.Bytes()
}
