// Package tracks reads the files that follow the audio of an episode in time:
// chapters and transcripts. It checks their structure and their times. It opens
// no files, requests no addresses and never repeats a title, a text or an
// address in a message.
package tracks

// Tolerance is how many seconds a time may exceed the duration of an episode,
// which is stated in whole seconds and may have been rounded in either direction.
const Tolerance = 1

// maxTime is about 31 years. It keeps every time countable in milliseconds.
const maxTime = 1_000_000_000

// Chapter is one entry of a chapters file, in the order of the file.
type Chapter struct {
	Start float64  // seconds, exactly as a reader of the JSON file has it
	End   *float64 // nil if not stated
	Title string   // as written; may be empty or blank
	// Hidden is "toc": false. Such an entry only carries metadata, so it is not
	// part of a visible list.
	Hidden bool
}

// Cue is one timed piece of a transcript.
type Cue struct {
	Start float64
	End   *float64 // nil if not stated, which only JSON allows
	// Line is where the cue starts in a text format, from 1. It is 0 in JSON.
	Line int
}
