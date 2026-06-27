// Command mididump prints a Standard MIDI File's division, tempo map and total
// length (ticks + seconds), to diagnose generated .mid files (e.g. a MuseScore
// export whose duration looks wrong). Usage: go run ./cmd/mididump file.mid
package main

import (
	"encoding/binary"
	"fmt"
	"os"
)

func readVLQ(b []byte, p int) (int, int) {
	v := 0
	for p < len(b) {
		c := b[p]
		p++
		v = v<<7 | int(c&0x7f)
		if c&0x80 == 0 {
			break
		}
	}
	return v, p
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: mididump file.mid")
		os.Exit(1)
	}
	b, err := os.ReadFile(os.Args[1]) // #nosec G304 G703 -- local CLI debug tool; the path is an explicit operator argument
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	if len(b) < 14 || string(b[0:4]) != "MThd" {
		fmt.Println("not a SMF")
		os.Exit(1)
	}
	format := int(binary.BigEndian.Uint16(b[8:10]))
	ntrk := int(binary.BigEndian.Uint16(b[10:12]))
	div := int(binary.BigEndian.Uint16(b[12:14]))
	fmt.Printf("format=%d tracks=%d division(ppq)=%d\n", format, ntrk, div)

	type te struct{ tick, usPerQ int }
	var tempos []te
	maxTick := 0
	noteOns := 0
	pos := 14
	for pos+8 <= len(b) && string(b[pos:pos+4]) == "MTrk" {
		ln := int(binary.BigEndian.Uint32(b[pos+4 : pos+8]))
		i := pos + 8
		end := i + ln
		if end > len(b) {
			end = len(b)
		}
		pos = end
		abs := 0
		var run byte
		for i < end {
			var d int
			d, i = readVLQ(b, i)
			abs += d
			if i >= end {
				break
			}
			st := b[i]
			switch {
			case st == 0xFF:
				mt := b[i+1]
				l, ds := readVLQ(b, i+2)
				if mt == 0x51 && l == 3 {
					tempos = append(tempos, te{abs, int(b[ds])<<16 | int(b[ds+1])<<8 | int(b[ds+2])})
				}
				i = ds + l
				run = 0
			case st == 0xF0 || st == 0xF7:
				l, ds := readVLQ(b, i+1)
				i = ds + l
				run = 0
			default:
				var sb byte
				var ds int
				if st&0x80 != 0 {
					sb, run, ds = st, st, i+1
				} else {
					sb, ds = run, i
				}
				n := 2
				if sb&0xF0 == 0xC0 || sb&0xF0 == 0xD0 {
					n = 1
				}
				if sb&0xF0 == 0x90 && ds+1 < end && b[ds+1] != 0 {
					noteOns++
				}
				i = ds + n
			}
		}
		if abs > maxTick {
			maxTick = abs
		}
	}

	fmt.Printf("note-ons=%d  maxTick=%d  quarters=%.1f\n", noteOns, maxTick, float64(maxTick)/float64(div))
	fmt.Printf("tempo events=%d\n", len(tempos))
	for k, t := range tempos {
		if k < 10 || k >= len(tempos)-3 {
			fmt.Printf("  tick=%d bpm=%.2f (usPerQ=%d)\n", t.tick, 60000000.0/float64(t.usPerQ), t.usPerQ)
		} else if k == 10 {
			fmt.Println("  ...")
		}
	}
	secs, prev, cur := 0.0, 0, 500000
	for _, t := range tempos {
		secs += float64(t.tick-prev) / float64(div) * float64(cur) / 1e6
		prev, cur = t.tick, t.usPerQ
	}
	secs += float64(maxTick-prev) / float64(div) * float64(cur) / 1e6
	fmt.Printf("duration=%.1fs (%.2f min)\n", secs, secs/60)
}
