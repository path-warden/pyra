package strictjson

import (
	"strings"
	"testing"
)

type doc struct {
	Name  string   `json:"name"`
	On    bool     `json:"on"`
	N     int      `json:"n"`
	Items []string `json:"items"`
}

var docShape = &Shape{Kind: Object, Fields: map[string]*Shape{
	"name":  {Kind: String},
	"on":    {Kind: Bool},
	"n":     {Kind: Number},
	"items": {Kind: Array, Elem: &Shape{Kind: String}},
}, Required: []string{"name"}}

func TestDecode(t *testing.T) {
	var d doc
	if err := Decode([]byte(`{"name": "a", "on": true, "n": 2, "items": ["x"]}`), docShape, "doc", &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "a" || !d.On || d.N != 2 || len(d.Items) != 1 {
		t.Errorf("decoded %+v", d)
	}
	if err := Decode([]byte(`{"name": "a"}`), docShape, "doc", &doc{}); err != nil {
		t.Errorf("optional fields left out: %v", err)
	}
}

func TestDecodeRefuses(t *testing.T) {
	for _, c := range []struct{ name, data, want string }{
		{"not JSON", `{`, "doc"},
		{"not an object", `[]`, "doc: want an object"},
		{"unknown key", `{"name": "a", "x": 1}`, `doc: unknown field "x"`},
		{"differently cased key", `{"Name": "a"}`, `unknown field "Name"`},
		{"repeated key", `{"name": "a", "name": "b"}`, `"name" appears twice`},
		{"missing key", `{"on": true}`, `doc: missing field "name"`},
		{"string for a bool", `{"name": "a", "on": "true"}`, "doc.on: want true or false"},
		{"null for a bool", `{"name": "a", "on": null}`, "doc.on: want true or false"},
		{"null for a string", `{"name": null}`, "doc.name: want a string"},
		{"bool for a number", `{"name": "a", "n": true}`, "doc.n: want a number"},
		{"wrong element", `{"name": "a", "items": [1]}`, "doc.items[0]: want a string"},
		{"object for an array", `{"name": "a", "items": {}}`, "doc.items: want an array"},
		{"data after the document", `{"name": "a"} {}`, "data after the document"},
		{"fraction for an int", `{"name": "a", "n": 1.5}`, "n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := Decode([]byte(c.data), docShape, "doc", &doc{})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one containing %q", err, c.want)
			}
		})
	}
}
