// Package multitrack plays several PCM tracks of one recording in sync.
//
// A Mixer holds 16-bit tracks in memory, mixes them to stereo float32 and
// applies per-track gain, mute and solo with short ramps so changes do not
// click. It has no sound-device code: an output pulls frames with Render or
// Read, and may report what it has played through a Clock so that Position
// matches what is heard. Peaks summarizes a track for waveform drawing.
package multitrack

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Track is one 16-bit PCM track. Samples are interleaved by channel.
type Track struct {
	Name       string
	SampleRate int
	Channels   int // 1 or 2
	Samples    []int16
}

// Frames returns the number of sample frames in the track.
func (t *Track) Frames() int64 {
	if t.Channels <= 0 {
		return 0
	}
	return int64(len(t.Samples) / t.Channels)
}

// LoadWAV reads a 16-bit PCM WAV file. The track is named after the file.
func LoadWAV(path string) (*Track, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	track, err := ReadWAV(bufio.NewReaderSize(file, 1<<16))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	track.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return track, nil
}

const (
	formatPCM        = 1
	formatExtensible = 0xfffe
	// maxReserve is how many samples are allocated before any are read
	// (2 MiB). A larger data chunk grows as it is read, so a size field
	// larger than the file costs no memory.
	maxReserve = 1 << 20
)

// maxSamples bounds one track to about 3.4 hours of 44.1 kHz stereo (2 GiB
// of int16). It is a variable so tests can lower it.
var maxSamples int64 = 1 << 30

// ReadWAV reads a RIFF WAVE stream holding 16-bit PCM with one or two
// channels. Chunks other than "fmt " and "data" are skipped.
func ReadWAV(r io.Reader) (*Track, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, errors.New("multitrack: not a WAV file")
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return nil, errors.New("multitrack: not a WAV file")
	}
	track := &Track{}
	haveFormat := false
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(r, chunk[:]); err != nil {
			return nil, errors.New("multitrack: WAV file has no data chunk")
		}
		id, size := string(chunk[0:4]), int64(binary.LittleEndian.Uint32(chunk[4:8]))
		switch id {
		case "fmt ":
			if err := readFormat(r, size, track); err != nil {
				return nil, err
			}
			haveFormat = true
		case "data":
			if !haveFormat {
				return nil, errors.New("multitrack: WAV data chunk comes before its format")
			}
			if err := readSamples(r, size, track); err != nil {
				return nil, err
			}
			return track, nil
		default:
			if _, err := io.CopyN(io.Discard, r, size+size&1); err != nil {
				return nil, fmt.Errorf("multitrack: truncated %q chunk", id)
			}
		}
	}
}

func readFormat(r io.Reader, size int64, track *Track) error {
	if size < 16 || size > 1024 {
		return errors.New("multitrack: invalid WAV format chunk")
	}
	data := make([]byte, size+size&1)
	if _, err := io.ReadFull(r, data); err != nil {
		return errors.New("multitrack: truncated WAV format chunk")
	}
	format := binary.LittleEndian.Uint16(data[0:2])
	channels := int(binary.LittleEndian.Uint16(data[2:4]))
	rate := int(binary.LittleEndian.Uint32(data[4:8]))
	bits := binary.LittleEndian.Uint16(data[14:16])
	if format == formatExtensible && size >= 40 {
		// The sub-format GUID starts with the plain format code.
		format = binary.LittleEndian.Uint16(data[24:26])
	}
	if format != formatPCM || bits != 16 {
		return fmt.Errorf("multitrack: only 16-bit PCM WAV is supported (format %d, %d bits)", format, bits)
	}
	if channels != 1 && channels != 2 {
		return fmt.Errorf("multitrack: only mono or stereo WAV is supported (%d channels)", channels)
	}
	if rate < 8000 || rate > 192000 {
		return fmt.Errorf("multitrack: unsupported sample rate %d", rate)
	}
	track.Channels, track.SampleRate = channels, rate
	return nil
}

func readSamples(r io.Reader, size int64, track *Track) error {
	// Streaming writers may leave the size at its maximum, and recorders
	// that stop early leave it too large: read what is there, up to the
	// limit.
	count := min(size/2, maxSamples)
	samples := make([]int16, 0, min(count, maxReserve))
	buffer := make([]byte, 1<<16)
	for int64(len(samples)) < count {
		want := min(int64(len(buffer)), (count-int64(len(samples)))*2)
		n, err := io.ReadFull(r, buffer[:want])
		for i := 0; i+1 < n; i += 2 {
			samples = append(samples, int16(binary.LittleEndian.Uint16(buffer[i:])))
		}
		if err != nil {
			break
		}
	}
	// Keep whole frames only.
	samples = samples[:len(samples)-len(samples)%track.Channels]
	if len(samples) == 0 {
		return errors.New("multitrack: WAV file has no samples")
	}
	track.Samples = samples
	return nil
}
