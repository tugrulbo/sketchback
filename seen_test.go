package main

import "testing"

func TestOnlyMeasured(t *testing.T) {
	old := []Element{
		{"id": "note", "type": "text", "x": 10.0, "y": 20.0, "text": "T = 5", "author": "claude"},
		{"id": "box", "type": "rect", "x": 0.0, "y": 0.0, "w": 50.0, "h": 50.0, "author": "claude"},
	}
	// put: an element filled with the defaults as the window sends it, with the given fields changed
	put := func(id string, change Element) Op {
		el := Element{"stroke": "#1e1e1e", "fill": "transparent", "strokeWidth": 2.0, "roughness": 1.0, "fillStyle": "hachure", "strokeStyle": "solid", "seed": 7.0}
		for k, v := range old[indexOf(old, id)] {
			el[k] = v
		}
		if id == "note" {
			el["w"], el["h"], el["fontSize"] = 60.0, 33.0, 24.0
		}
		for k, v := range change {
			el[k] = v
		}
		return Op{"op": "put", "element": el}
	}
	cases := []struct {
		name string
		ops  []Op
		want bool
	}{
		{"measured size", []Op{put("note", nil)}, true},
		{"moved text", []Op{put("note", Element{"x": 90.0})}, false},
		{"edited text", []Op{put("note", Element{"text": "T = 4,8"})}, false},
		{"resized box", []Op{put("box", Element{"w": 80.0})}, false},
		{"measured and moved box", []Op{put("note", nil), put("box", Element{"x": 5.0})}, false},
		{"removed", []Op{{"op": "remove", "id": "note"}}, false},
	}
	for _, c := range cases {
		if got := onlyMeasured(old, c.ops); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
