package clock

import "time"

// One ASCII cell in linedisp/message selects the degree glyph in map_seg7.
const degreeSlot byte = '^'

// The actor acknowledges a successful sysfs write, not just queueing a command.
func (c *Clock) ShowTemperature(value int) bool {
	if value < -60 || value > 60 {
		return false
	}
	reply := make(chan bool, 1)
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case c.cmdCh <- clockCmd{kind: cmdTemperature, val: value, reply: reply}:
	case <-timer.C:
		return false
	}
	select {
	case ok := <-reply:
		return ok
	case <-timer.C:
		return false
	}
}

func (c *Clock) ClearTemperature() {
	select {
	case c.cmdCh <- clockCmd{kind: cmdClearTemperature}:
	case <-time.After(150 * time.Millisecond):
	}
}

func (c *Clock) overlayActive(now time.Time) bool {
	return (c.mode == modeVolume && now.Before(c.volUntil)) ||
		(c.mode == modeTemperature && now.Before(c.tempUntil))
}

func (c *Clock) renderTemperature(now time.Time) {
	if !now.Before(c.tempUntil) {
		c.toTime(now)
		return
	}
	if !c.tempDrawn {
		if c.registerGlyphs() != nil || c.writeText(append(c.appendNum(c.temp), degreeSlot), false) != nil {
			c.toTime(now)
			return
		}
		c.tempDrawn = true
	}
}
