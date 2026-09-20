package midi

import "testing"

// TestHumanizeTrackVelDucksMelodicNotDrums verifies the chord-duck lowers the
// accent on a dense melodic downbeat but leaves percussion (channel 9) at full
// accent, since independent drum voices firing together aren't a chord spike.
func TestHumanizeTrackVelDucksMelodicNotDrums(t *testing.T) {
	lv := humanLevels[2]
	sigs := []sigSeg{{0, 480, 1920}}
	noteCount := map[int]int{0: 3} // 3 simultaneous melodic voices at tick 0

	melodic := []smfEvent{{0, []byte{0x90, 60, 100}}}
	humanizeTrackVel(melodic, lv, sigs, 480, 30, noteCount)
	melodicVel := int(melodic[0].b[2])

	drums := []smfEvent{{0, []byte{0x99, 36, 100}}} // channel 9 (0x90|9)
	humanizeTrackVel(drums, lv, sigs, 480, 30, noteCount)
	drumVel := int(drums[0].b[2])

	// Same tick, same base velocity, same on-beat downbeat accent: the ducked
	// melodic note must land below the un-ducked drum hit.
	if melodicVel >= drumVel {
		t.Fatalf("expected ducked melodic velocity < un-ducked drum velocity, got melodic=%d drum=%d", melodicVel, drumVel)
	}
}
