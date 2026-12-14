package strategy

import "testing"

func TestMinifyJSON(t *testing.T) {
	raw := " {\n \"a\": 12345678901234567890123, \"a\": \" a  b\\u0020\", \"n\": -0.0e+5\n} "
	want := "{\"a\":12345678901234567890123,\"a\":\" a  b\\u0020\",\"n\":-0.0e+5}"
	if got, _ := minifyJSON(Meta{}, raw); got != want {
		t.Error(got)
	}
	for _, in := range []string{"1 ", " {bad}", "header\n[ 1 ]", "[1]\n[2]"} {
		if got, _ := minifyJSON(Meta{}, in); got != in {
			t.Error(in)
		}
	}
}
