package main

import "testing"

func TestToolbarAlignment(t *testing.T) {
	for lang := range 3 {
		for _, sample := range [][2]int{{880, 340}, {980, 446}, {1064, 400}, {1100, 242}, {1180, 424}, {1250, 510}, {1440, 576}, {1600, 500}} {
			width, peek := sample[0], sample[1]
			b := toolbarSize(width, peek, lang)
			if b.Search+11 != peek {
				t.Fatalf("search detached at %v: %+v", sample, b)
			}
		}
		for width := 880; width <= 2560; width += 10 {
			for _, peek := range []int{0, minPeek, width / 3, width - 321, width} {
				b := toolbarSize(width, peek, lang)
				if b.Password < 140 || b.Password <= max(b.Volume, b.Level, b.Format) || b.Search < minPeek-11 || b.Search > width/2 {
					t.Fatalf("width %d preview %d lang %d: %+v", width, peek, lang, b)
				}
			}
		}
	}
}
