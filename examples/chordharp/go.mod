// The chord harp's phone app. It is its own module because it shares the
// synthesizer with the terminal app in the tui module, which the root module
// does not depend on.
module github.com/DonaldMurillo/gofastr-native/examples/chordharp

go 1.27.4

require (
	github.com/DonaldMurillo/gofastr-native v0.0.0
	github.com/DonaldMurillo/gofastr-native/tui v0.3.0
	golang.org/x/sys v0.50.0
)

require (
	github.com/DonaldMurillo/gofastr v0.100.0 // indirect
	github.com/makiuchi-d/gozxing v0.1.1 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/mobile v0.0.0-20261011034528-197770444867 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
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
