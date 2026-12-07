package multitrack

// Peaks is a min/max summary of a track, one pair per bucket of frames,
// across all channels. Compute it once and fold buckets to any width.
type Peaks struct {
	Bucket int // frames per bucket
	Frames int64
	min    []int16
	max    []int16
}

// DefaultBucket is 256 frames: about 5.8 ms at 44.1 kHz, so a five-minute
// track has about 52,000 buckets.
const DefaultBucket = 256

// NewPeaks summarizes t with bucket frames per bucket. A bucket of zero or
// less uses DefaultBucket.
func NewPeaks(t *Track, bucket int) *Peaks {
	if bucket <= 0 {
		bucket = DefaultBucket
	}
	frames := t.Frames()
	count := int((frames + int64(bucket) - 1) / int64(bucket))
	p := &Peaks{Bucket: bucket, Frames: frames, min: make([]int16, count), max: make([]int16, count)}
	step := bucket * t.Channels
	for i := range count {
		chunk := t.Samples[i*step : min(len(t.Samples), (i+1)*step)]
		lo, hi := chunk[0], chunk[0]
		for _, s := range chunk[1:] {
			lo, hi = min(lo, s), max(hi, s)
		}
		p.min[i], p.max[i] = lo, hi
	}
	return p
}

// Len returns the number of buckets.
func (p *Peaks) Len() int { return len(p.min) }

// Range returns the lowest and highest sample in buckets [from, to), scaled
// to [-1, 1]. An empty or out-of-range span returns 0, 0.
func (p *Peaks) Range(from, to int) (lo, hi float32) {
	from, to = max(0, from), min(len(p.min), to)
	if from >= to {
		return 0, 0
	}
	a, b := p.min[from], p.max[from]
	for i := from + 1; i < to; i++ {
		a, b = min(a, p.min[i]), max(b, p.max[i])
	}
	return float32(a) / 32768, float32(b) / 32768
}
