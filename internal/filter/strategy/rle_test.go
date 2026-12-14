package strategy

import "testing"

func TestNumberedRLE(t *testing.T) {
	raw := "1|start\n2|  retry failed\n3|  retry failed\n4|  retry failed\n5| retry failed\n6|done"
	if got, _ := rle(Meta{}, raw); got != "1|start\n2|  retry failed [x3 · lines 2–4]\n5| retry failed\n6|done" {
		t.Error(got)
	}
	if got, _ := rle(Meta{}, "repeat\nrepeat\nrepeat"); got != "repeat [x3]" {
		t.Error(got)
	}
}
