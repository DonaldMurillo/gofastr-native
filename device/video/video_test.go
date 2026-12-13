package video

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPlayerValidation(t *testing.T) {
	valid := []Player{
		{LocalPath: "clips/intro.mp4"},
		{LocalPath: "nested/dir/demo.webm", Title: "Demo clip", InitialPositionMillis: 1500, Muted: true, Loop: true, AutoPlay: false, PosterLabel: "Opening frame"},
		{LocalPath: "sample.M4V"},
		{StreamURL: "https://media.example.com/live/stream.mp4"},
		{StreamURL: "https://media.example.com:8443/v/clip.webm?quality=hd", Title: "Remote stream", AutoPlay: true},
		{StreamURL: "https://127.0.0.1/clip.mp4"},
		{StreamURL: "https://[::1]:8443/clip.mp4"},
		{LocalPath: strings.Repeat("a", MaxLocalPathBytes-4) + ".mp4"},
		{StreamURL: "https://example.com/" + strings.Repeat("a", MaxStreamURLBytes-len("https://example.com/"))},
		{LocalPath: "clip.mp4", Title: strings.Repeat("t", MaxTitleBytes), PosterLabel: strings.Repeat("p", MaxPosterLabelBytes), InitialPositionMillis: MaxPositionMillis},
	}
	for _, player := range valid {
		if err := player.Validate(); err != nil {
			t.Errorf("valid player %+v rejected: %v", player, err)
		}
		if err := player.Source().Validate(); err != nil {
			t.Errorf("valid source %+v rejected: %v", player.Source(), err)
		}
	}

	if got := (Player{LocalPath: "a.mp4"}).RequiredOperation(); got != PlayLocal {
		t.Fatalf("local RequiredOperation = %q, want %q", got, PlayLocal)
	}
	if got := (Player{StreamURL: "https://example.com/a.mp4"}).RequiredOperation(); got != PlayStream {
		t.Fatalf("stream RequiredOperation = %q, want %q", got, PlayStream)
	}
	if got := (Player{}).RequiredOperation(); got != "" {
		t.Fatalf("empty RequiredOperation = %q, want empty", got)
	}
	if got := (Player{LocalPath: "a.mp4", StreamURL: "https://example.com/a.mp4"}).RequiredOperation(); got != "" {
		t.Fatalf("ambiguous RequiredOperation = %q, want empty", got)
	}
}

func TestPlayerRejectsInvalidInputs(t *testing.T) {
	cases := map[string]Player{
		"empty":                 {},
		"both sources":          {LocalPath: "a.mp4", StreamURL: "https://example.com/a.mp4"},
		"parent traversal":      {LocalPath: "../secret.mp4"},
		"nested traversal":      {LocalPath: "clips/../../secret.mp4"},
		"inline dotdot":         {LocalPath: "clips/a..b.mp4"},
		"current dir segment":   {LocalPath: "./clip.mp4"},
		"leading slash":         {LocalPath: "/data/clip.mp4"},
		"trailing slash":        {LocalPath: "clips/clip.mp4/"},
		"double slash":          {LocalPath: "clips//clip.mp4"},
		"backslash":             {LocalPath: `clips\clip.mp4`},
		"drive letter":          {LocalPath: "C:/clip.mp4"},
		"file scheme in local":  {LocalPath: "file:///clip.mp4"},
		"query in local":        {LocalPath: "clip.mp4?x=1"},
		"fragment in local":     {LocalPath: "clip.mp4#t=1"},
		"bad extension":         {LocalPath: "clips/clip.mkv"},
		"no extension":          {LocalPath: "clips/clip"},
		"extension only":        {LocalPath: ".mp4"},
		"nested extension only": {LocalPath: "clips/.webm"},
		"local control char":    {LocalPath: "clips/a\x00.mp4"},
		"local newline":         {LocalPath: "clips/a\n.mp4"},
		"local leading space":   {LocalPath: " clips/a.mp4"},
		"local segment space":   {LocalPath: "clips /a.mp4"},
		"local too long":        {LocalPath: strings.Repeat("a", MaxLocalPathBytes-3) + ".mp4"},
		"http stream":           {StreamURL: "http://example.com/clip.mp4"},
		"file stream":           {StreamURL: "file:///tmp/clip.mp4"},
		"content stream":        {StreamURL: "content://media/external/video/1"},
		"javascript stream":     {StreamURL: "javascript:alert(1)"},
		"data stream":           {StreamURL: "data:video/mp4;base64,AAAA"},
		"rtsp stream":           {StreamURL: "rtsp://example.com/stream"},
		"uppercase scheme":      {StreamURL: "HTTPS://example.com/clip.mp4"},
		"userinfo":              {StreamURL: "https://user:pass@example.com/clip.mp4"},
		"user only":             {StreamURL: "https://token@example.com/clip.mp4"},
		"empty userinfo":        {StreamURL: "https://@example.com/clip.mp4"},
		"missing host":          {StreamURL: "https:///clip.mp4"},
		"trailing colon":        {StreamURL: "https://example.com:/clip.mp4"},
		"zero port":             {StreamURL: "https://example.com:0/clip.mp4"},
		"overflow port":         {StreamURL: "https://example.com:70000/clip.mp4"},
		"stream whitespace":     {StreamURL: "https://example.com/clip 1.mp4"},
		"stream control char":   {StreamURL: "https://example.com/clip\x00.mp4"},
		"stream backslash":      {StreamURL: `https://example.com\clip.mp4`},
		"stream too long":       {StreamURL: "https://example.com/" + strings.Repeat("a", MaxStreamURLBytes-len("https://example.com/")+1)},
		"blank title":           {LocalPath: "clip.mp4", Title: "   "},
		"title control char":    {LocalPath: "clip.mp4", Title: "Demo\nLine"},
		"title too long":        {LocalPath: "clip.mp4", Title: strings.Repeat("a", MaxTitleBytes+1)},
		"blank poster":          {LocalPath: "clip.mp4", PosterLabel: "  \t "},
		"poster control char":   {LocalPath: "clip.mp4", PosterLabel: "Poster\x00"},
		"poster too long":       {LocalPath: "clip.mp4", PosterLabel: strings.Repeat("a", MaxPosterLabelBytes+1)},
		"negative initial pos":  {LocalPath: "clip.mp4", InitialPositionMillis: -1},
		"excessive initial pos": {LocalPath: "clip.mp4", InitialPositionMillis: MaxPositionMillis + 1},
		"invalid utf8 local":    {LocalPath: "clips/\xff.mp4"},
		"invalid utf8 stream":   {StreamURL: "https://example.com/\xff.mp4"},
		"numeric tld host":      {StreamURL: "https://example.123/clip.mp4"},
		"underscore host":       {StreamURL: "https://bad_host.example.com/clip.mp4"},
	}
	for name, player := range cases {
		t.Run(name, func(t *testing.T) {
			if err := player.Validate(); err == nil {
				t.Fatalf("accepted invalid player %+v", player)
			}
		})
	}
}

func TestPlaybackEventValidation(t *testing.T) {
	for _, valid := range []PlaybackEvent{
		{State: StateIdle},
		{State: StateLoading},
		{State: StateReady, DurationMillis: 12000},
		{State: StatePlaying, PositionMillis: 5000, DurationMillis: 12000},
		{State: StatePlaying, PositionMillis: 5000, DurationMillis: 12000, PictureInPicture: true},
		{State: StatePaused, PositionMillis: 5000, DurationMillis: 12000, PictureInPicture: true},
		{State: StatePaused, PositionMillis: 5000, DurationMillis: 12000},
		{State: StatePlaying, PositionMillis: 5000, DurationMillis: 0}, // unknown live/stream duration
		{State: StateEnded, PositionMillis: 12000, DurationMillis: 12000},
		{State: StateError, ErrorCode: ErrorUnsupported},
		{State: StateError, ErrorCode: ErrorNetwork},
		{State: StateError, ErrorCode: ErrorDecode},
		{State: StateError, ErrorCode: ErrorUnavailable},
		{State: StateError, ErrorCode: ErrorFailed},
	} {
		if err := valid.Validate(); err != nil {
			t.Errorf("valid event %+v rejected: %v", valid, err)
		}
	}

	for name, invalid := range map[string]PlaybackEvent{
		"empty state":         {},
		"unknown state":       {State: "buffering"},
		"negative position":   {State: StatePlaying, PositionMillis: -1, DurationMillis: 1000},
		"negative duration":   {State: StatePlaying, PositionMillis: 0, DurationMillis: -1},
		"position > duration": {State: StatePlaying, PositionMillis: 1001, DurationMillis: 1000},
		"overflow position":   {State: StatePlaying, PositionMillis: MaxPositionMillis + 1},
		"overflow duration":   {State: StateReady, DurationMillis: MaxPositionMillis + 1},
		"error without code":  {State: StateError},
		"raw error message":   {State: StateError, ErrorCode: "java.io.IOException: https://secret.example"},
		"code on non-error":   {State: StatePlaying, ErrorCode: ErrorFailed},
		"code on idle":        {State: StateIdle, ErrorCode: ErrorUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			if err := invalid.Validate(); err == nil {
				t.Fatalf("accepted invalid event %+v", invalid)
			}
		})
	}
}

func TestClampPosition(t *testing.T) {
	for _, tc := range []struct {
		pos, dur, want int64
	}{
		{-50, 10000, 0},
		{0, 10000, 0},
		{3500, 10000, 3500},
		{15000, 10000, 10000},
		{5000, 0, 5000},
		{MaxPositionMillis + 10, 0, MaxPositionMillis},
		{-1, 0, 0},
	} {
		if got := ClampPosition(tc.pos, tc.dur); got != tc.want {
			t.Errorf("ClampPosition(%d, %d) = %d, want %d", tc.pos, tc.dur, got, tc.want)
		}
	}
}

func TestPlayerJSONRoundTripDefaults(t *testing.T) {
	original := Player{
		LocalPath:             "clips/sample.mp4",
		Title:                 "Sample Clip",
		InitialPositionMillis: 2500,
		Muted:                 true,
		Loop:                  true,
		PosterLabel:           "Sample poster",
	}
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "autoPlay") {
		t.Fatalf("default autoPlay=false should be omitted from JSON: %s", encoded)
	}
	if strings.Contains(string(encoded), "allowPictureInPicture") {
		t.Fatalf("default allowPictureInPicture=false should be omitted from JSON: %s", encoded)
	}
	var decoded Player
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != original || decoded.AutoPlay || decoded.AllowPictureInPicture {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", decoded, original)
	}
}

func TestPictureInPictureJSONRoundTrip(t *testing.T) {
	if PictureInPicture != "picture-in-picture" {
		t.Fatalf("PictureInPicture = %q, want picture-in-picture", PictureInPicture)
	}
	player := Player{
		LocalPath:             "clips/sample.mp4",
		Title:                 "PiP Clip",
		AllowPictureInPicture: true,
	}
	if err := player.Validate(); err != nil {
		t.Fatalf("valid PiP player rejected: %v", err)
	}
	encodedPlayer, err := json.Marshal(player)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encodedPlayer), `"allowPictureInPicture":true`) {
		t.Fatalf("expected allowPictureInPicture in JSON: %s", encodedPlayer)
	}
	var decodedPlayer Player
	decPlayer := json.NewDecoder(strings.NewReader(string(encodedPlayer)))
	decPlayer.DisallowUnknownFields()
	if err := decPlayer.Decode(&decodedPlayer); err != nil {
		t.Fatal(err)
	}
	if decodedPlayer != player {
		t.Fatalf("player round-trip = %+v, want %+v", decodedPlayer, player)
	}

	defaultEvent := PlaybackEvent{State: StatePlaying, PositionMillis: 1000, DurationMillis: 5000}
	encodedDefault, err := json.Marshal(defaultEvent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedDefault), "pictureInPicture") {
		t.Fatalf("default pictureInPicture=false should be omitted from JSON: %s", encodedDefault)
	}

	pipEvent := PlaybackEvent{State: StatePlaying, PositionMillis: 1000, DurationMillis: 5000, PictureInPicture: true}
	if err := pipEvent.Validate(); err != nil {
		t.Fatalf("valid PiP event rejected: %v", err)
	}
	encodedPip, err := json.Marshal(pipEvent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encodedPip), `"pictureInPicture":true`) {
		t.Fatalf("expected pictureInPicture in JSON: %s", encodedPip)
	}
	var decodedPip PlaybackEvent
	decPip := json.NewDecoder(strings.NewReader(string(encodedPip)))
	decPip.DisallowUnknownFields()
	if err := decPip.Decode(&decodedPip); err != nil {
		t.Fatal(err)
	}
	if decodedPip != pipEvent {
		t.Fatalf("event round-trip = %+v, want %+v", decodedPip, pipEvent)
	}

	// Explicit pictureInPicture:false from a renderer decodes cleanly without unknown-field errors.
	var decodedFalse PlaybackEvent
	decFalse := json.NewDecoder(strings.NewReader(`{"state":"playing","positionMillis":1000,"durationMillis":5000,"pictureInPicture":false}`))
	decFalse.DisallowUnknownFields()
	if err := decFalse.Decode(&decodedFalse); err != nil {
		t.Fatal(err)
	}
	if decodedFalse.PictureInPicture || decodedFalse.Validate() != nil {
		t.Fatalf("explicit false decode = %+v", decodedFalse)
	}
}
