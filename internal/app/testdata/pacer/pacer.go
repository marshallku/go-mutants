// Package pacer spaces out jobs that are not urgent.
package pacer

import "time"

const pause = 2 * time.Second

func urgent(priority int) bool {
	if priority > 5 {
		return true
	}
	return false
}

// Wait pauses before a job unless its priority is urgent.
func Wait(priority int) {
	if urgent(priority) {
		return
	}
	time.Sleep(pause)
}
