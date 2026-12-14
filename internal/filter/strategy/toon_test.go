package strategy

import "testing"

func TestToon(t *testing.T) {
	in := `[{"id":12345678901234567890,"value":"x,y"},{"value":"null","id":null},{"id":3,"value":false}]`
	want := "[3]{id,value}:\n  12345678901234567890,\"x,y\"\n  null,\"null\"\n  3,false"
	if got, _ := toon(Meta{}, in); got != want {
		t.Error(got)
	}
	for _, in := range []string{`[{"a":1,"a":2},{"a":3}]`, `[{"a":1},{"b":2}]`, `[{"a":[]},{"a":[]}]`, `[{"a,b":1},{"a,b":2}]`, `[{"a":1}]`, `[{},{}]`, `[1,2]`, `[{"a":1},`} {
		if got, _ := toon(Meta{}, in); got != in {
			t.Error(in)
		}
	}
}
