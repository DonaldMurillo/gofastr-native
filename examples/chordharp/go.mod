// The chord harp's phone app shares its synthesizer with the terminal app.
module github.com/DonaldMurillo/gofastr-native/examples/chordharp

go 1.27.5

require (
	github.com/DonaldMurillo/gofastr-native v0.0.0
	github.com/DonaldMurillo/gofastr-native/tui v0.16.0
	golang.org/x/sys v0.51.0
)

require (
	github.com/DonaldMurillo/gofastr v0.103.0 // indirect
	github.com/makiuchi-d/gozxing v0.1.1 // indirect
	golang.org/x/image v0.49.0 // indirect
	golang.org/x/mobile v0.0.0-20261011034528-197770444867 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
	golang.org/x/xerrors v0.0.0-20200804184101-5ec99f83aff1 // indirect
)

replace (
	github.com/DonaldMurillo/gofastr-native => ../..
	github.com/DonaldMurillo/gofastr-native/tui => ../../tui
)

tool (
	github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native
	golang.org/x/mobile/cmd/gobind
	golang.org/x/mobile/cmd/gomobile
)
