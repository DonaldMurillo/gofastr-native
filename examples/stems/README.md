# Stems

Two small programs that play WAV stems of one recording in sync, using
[`device/audio/multitrack`](../../device/audio/multitrack) for mixing and
Ebitengine audio for output. They build for macOS and Windows; they have
been run on macOS only.

`stems` is a desktop window built with [`render/desktop`](../../render/desktop):
one row per track with Mute and Solo checkboxes, a Gain slider (0 to 2) and a
waveform. All waveforms share one playhead; press or drag on any waveform to
seek. Play/Pause and Back 10 s are in the top row.

```sh
GOWORK=off go run ./examples/stems/cmd/stems vocals.wav drums.wav bass.wav other.wav
```

`-muted` starts playing with every track muted, to watch the playhead
without sound.

`playstems` is a smaller keyboard player that does not use the desktop
renderer: Space plays or pauses, Left and Right seek 5 s, 1-9 mute a track,
Shift+1-9 solo it, and - and = change its gain. `-check 4s` plays muted and
prints playhead drift against the wall clock.

The tracks must be 16-bit PCM WAV at one sample rate. They are held in
memory as int16: about 56 MB per five-minute stereo track at 44.1 kHz.
