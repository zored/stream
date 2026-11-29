package trackknob

import (
	"testing"
	"time"
)

func TestTrackKnob(t *testing.T) {
	var got []string
	k := &Knob{
		Seek: func(d int) error { got = append(got, map[int]string{1: "seek+", -1: "seek-"}[d]); return nil },
		Skip: func(d int) error { got = append(got, map[int]string{1: "next", -1: "prev"}[d]); return nil },
		Play: func() error { got = append(got, "play"); return nil },
		Like: func() error { got = append(got, "like"); return nil },
	}
	k.Turn(1)
	k.Down()
	k.Turn(-1)
	time.Sleep(Hold + 50*time.Millisecond)
	k.Up()
	k.Down()
	k.Up()
	k.Down()
	time.Sleep(Hold + 50*time.Millisecond)
	k.Up()
	want := []string{"seek+", "prev", "play", "like"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
