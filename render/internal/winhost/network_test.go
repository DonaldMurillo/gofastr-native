package winhost

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func TestNetworkProbeStatus(t *testing.T) {
	wifi := networkInterface{Type: ifTypeIEEE80211, PhysicalMedium: ndisMediumNative80211}
	failure := errors.New("unavailable")
	for _, test := range []struct {
		name         string
		connectivity uint32
		connErr      error
		route        networkInterface
		routeErr     error
		cost         uint32
		costErr      error
		want         network.Result
		wantErr      bool
	}{
		{name: "disconnected", connectivity: 0, route: wifi, cost: nlmCostVariable, want: network.Result{Transport: "none"}},
		{name: "no traffic only", connectivity: 0x1 | 0x2, route: wifi, want: network.Result{Transport: "none"}},
		{name: "internet over wifi", connectivity: nlmIPv4Internet | nlmIPv6LocalNetwork, route: wifi, cost: 0x1,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "IPv4 internet only", connectivity: nlmIPv4Internet, route: wifi, cost: 0x1,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "IPv6 internet only", connectivity: nlmIPv6Internet, route: networkInterface{Type: ifTypeEthernet}, cost: 0x1,
			want: network.Result{Connected: true, Transport: "ethernet", Validated: true}},
		{name: "IPv4 local network only", connectivity: nlmIPv4LocalNetwork, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv6 local network only", connectivity: nlmIPv6LocalNetwork, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv4 subnet only", connectivity: nlmIPv4Subnet, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv6 subnet only", connectivity: nlmIPv6Subnet, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "fixed cost", connectivity: nlmIPv4Internet, route: networkInterface{Type: ifTypeWWANPP}, cost: nlmCostFixed,
			want: network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true}},
		{name: "roaming", connectivity: nlmIPv4Internet, route: networkInterface{Type: ifTypeWWANPP2}, cost: 0x1 | nlmCostRoaming,
			want: network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true}},
		{name: "over data limit", connectivity: nlmIPv4Internet, route: wifi, cost: nlmCostVariable | nlmCostOverDataLimit,
			want: network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}},
		{name: "over data limit alone", connectivity: nlmIPv4Internet, route: wifi, cost: nlmCostOverDataLimit,
			want: network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}},
		{name: "congested is unmetered", connectivity: nlmIPv4Internet, route: wifi, cost: 0x1 | 0x20000,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "route unknown", connectivity: nlmIPv4Internet, routeErr: failure, cost: nlmCostVariable,
			want: network.Result{Connected: true, Transport: "other", Metered: true, Validated: true}},
		{name: "cost unknown", connectivity: nlmIPv4Internet, route: wifi, costErr: failure,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "connectivity failure", connErr: failure, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var routed, costed bool
			probe := networkProbe{
				connectivity: func() (uint32, error) { return test.connectivity, test.connErr },
				route:        func() (networkInterface, error) { routed = true; return test.route, test.routeErr },
				cost:         func() (uint32, error) { costed = true; return test.cost, test.costErr },
			}
			got, err := probe.status()
			if (err != nil) != test.wantErr || got != test.want {
				t.Fatalf("status() = %+v, %v; want %+v, error %v", got, err, test.want, test.wantErr)
			}
			if err != nil {
				return
			}
			if err := (network.Request{Operation: network.Status}).Accept(got); err != nil {
				t.Fatalf("contract rejected %+v: %v", got, err)
			}
			if !got.Connected && (routed || costed) {
				t.Fatal("a disconnected snapshot looked up the route or cost")
			}
		})
	}
}

func TestNetworkTransport(t *testing.T) {
	for _, test := range []struct {
		route networkInterface
		want  string
	}{
		{networkInterface{Type: ifTypeIEEE80211}, "wifi"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumNative80211}, "wifi"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumWirelessLAN}, "wifi"},
		{networkInterface{Type: ifTypeWWANPP}, "cellular"},
		{networkInterface{Type: ifTypeWWANPP2}, "cellular"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumWirelessWAN}, "cellular"},
		{networkInterface{Type: ifTypePPP, PhysicalMedium: ndisMediumWirelessWAN}, "cellular"},
		{networkInterface{Type: ifTypePPP}, "vpn"},
		{networkInterface{Type: ifTypeTunnel}, "vpn"},
		{networkInterface{Type: ifTypePropVirtual}, "vpn"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: 14}, "ethernet"},
		{networkInterface{Type: 24}, "other"}, // software loopback
		{networkInterface{}, "other"},
	} {
		if got := networkTransport(test.route); got != test.want {
			t.Errorf("networkTransport(%+v) = %q, want %q", test.route, got, test.want)
		}
	}
}

func TestNetworkServiceAnswersOnceThroughPost(t *testing.T) {
	posted := make(chan func(), 2)
	post := func(apply func()) { posted <- apply }
	want := network.Result{Connected: true, Transport: "ethernet", Validated: true}
	reads := 0
	service := networkService(post, func() (network.Result, error) { reads++; return want, nil }, time.Minute)
	var answers []network.Result
	service(func(result network.Result, err error) {
		if err != nil {
			t.Errorf("answer error: %v", err)
		}
		answers = append(answers, result)
	})
	if len(answers) != 0 {
		t.Fatal("the service answered before posting to the window thread")
	}
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("the service never posted its answer")
	}
	select {
	case <-posted:
		t.Fatal("the service posted twice")
	case <-time.After(50 * time.Millisecond):
	}
	if reads != 1 || len(answers) != 1 || answers[0] != want {
		t.Fatalf("reads %d, answers %+v", reads, answers)
	}
}

func TestNetworkServiceReturnsOffThread(t *testing.T) {
	posted := make(chan func(), 2)
	started := make(chan struct{})
	release := make(chan struct{})
	service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
		close(started)
		<-release
		return network.Result{Connected: true, Transport: "ethernet", Validated: true}, nil
	}, 5*time.Second)
	returned := make(chan struct{})
	var got network.Result
	go func() {
		service(func(result network.Result, err error) {
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			got = result
		})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("networkService blocked the caller while the read was in flight")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("networkService never started the read goroutine")
	}
	close(release)
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("networkService never posted after read completed")
	}
	if !got.Connected || got.Transport != "ethernet" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestNetworkServiceTimesOut(t *testing.T) {
	baseline := runtime.NumGoroutine()
	const runs = 8
	for i := range runs {
		posted := make(chan func(), 2)
		release := make(chan struct{})
		finished := make(chan struct{})
		service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
			defer close(finished)
			<-release
			return network.Result{Connected: true, Transport: "wifi"}, nil
		}, 10*time.Millisecond)
		var got error
		answers := 0
		service(func(_ network.Result, err error) { answers++; got = err })
		select {
		case apply := <-posted:
			apply()
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatalf("run %d: a stuck read never timed out", i)
		}
		close(release)
		<-finished
		if i == 0 {
			select {
			case <-posted:
				t.Fatal("a late read posted a second answer")
			case <-time.After(50 * time.Millisecond):
			}
		}
		if answers != 1 || !errors.Is(got, errNetworkTimeout) {
			t.Fatalf("run %d: answers %d, error %v", i, answers, got)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		runtime.Gosched()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed-out reads leaked goroutines: baseline %d, now %d", baseline, runtime.NumGoroutine())
}

func TestNetworkServiceForwardsErrorOnce(t *testing.T) {
	posted := make(chan func(), 2)
	wantErr := errors.New("network: COM HRESULT 0x80004005")
	service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
		return network.Result{Connected: true, Transport: "wifi"}, wantErr
	}, time.Minute)
	var gotErr error
	answers := 0
	service(func(_ network.Result, err error) { answers++; gotErr = err })
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("error snapshot never posted")
	}
	select {
	case <-posted:
		t.Fatal("error snapshot posted twice")
	case <-time.After(50 * time.Millisecond):
	}
	if answers != 1 || !errors.Is(gotErr, wantErr) {
		t.Fatalf("answers %d, error %v", answers, gotErr)
	}
}
