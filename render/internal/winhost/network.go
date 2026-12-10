package winhost

import (
	"errors"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/network"
)

// NLM_CONNECTIVITY flags from the Network List Manager.
const (
	nlmIPv4Subnet       = 0x10
	nlmIPv4LocalNetwork = 0x20
	nlmIPv4Internet     = 0x40
	nlmIPv6Subnet       = 0x100
	nlmIPv6LocalNetwork = 0x200
	nlmIPv6Internet     = 0x400

	nlmReachable = nlmIPv4Subnet | nlmIPv4LocalNetwork | nlmIPv4Internet | nlmIPv6Subnet | nlmIPv6LocalNetwork | nlmIPv6Internet
	nlmInternet  = nlmIPv4Internet | nlmIPv6Internet
)

// NLM_CONNECTION_COST flags. Unrestricted (0x1) and unknown (0) are unmetered.
const (
	nlmCostFixed         = 0x2
	nlmCostVariable      = 0x4
	nlmCostOverDataLimit = 0x10000
	nlmCostRoaming       = 0x40000

	nlmCostMetered = nlmCostFixed | nlmCostVariable | nlmCostOverDataLimit | nlmCostRoaming
)

// IANA ifType values and NDIS_PHYSICAL_MEDIUM values reported by GetIfEntry2.
const (
	ifTypeEthernet    = 6
	ifTypePPP         = 23
	ifTypePropVirtual = 53
	ifTypeIEEE80211   = 71
	ifTypeTunnel      = 131
	ifTypeWWANPP      = 243
	ifTypeWWANPP2     = 244

	ndisMediumWirelessLAN = 1
	ndisMediumWirelessWAN = 8
	ndisMediumNative80211 = 9
)

// networkTimeout bounds a snapshot when the network list service is slow.
const networkTimeout = 5 * time.Second

var errNetworkTimeout = errors.New("network: Windows did not report a status in time")

// networkInterface describes the interface that carries the default route.
type networkInterface struct {
	Type           uint32
	PhysicalMedium uint32
}

// networkProbe reads the raw Windows observations behind one snapshot.
// connectivity returns NLM_CONNECTIVITY flags, route the default-route
// interface and cost the machine-wide NLM_CONNECTION_COST flags.
type networkProbe struct {
	connectivity func() (uint32, error)
	route        func() (networkInterface, error)
	cost         func() (uint32, error)
}

// status maps the probe's observations into the shared contract. Only a
// connectivity failure fails the snapshot. A missing route reports "other"
// and a missing cost reports an unmetered connection.
func (probe networkProbe) status() (network.Result, error) {
	flags, err := probe.connectivity()
	if err != nil {
		return network.Result{}, err
	}
	if flags&nlmReachable == 0 {
		return network.Result{Transport: "none"}, nil
	}
	result := network.Result{Connected: true, Transport: "other", Validated: flags&nlmInternet != 0}
	if route, err := probe.route(); err == nil {
		result.Transport = networkTransport(route)
	}
	if cost, err := probe.cost(); err == nil {
		result.Metered = cost&nlmCostMetered != 0
	}
	return result, nil
}

// networkTransport names the contract transport for a Windows interface.
// PPP, tunnel and proprietary virtual interfaces are reported as VPNs. VPN
// clients that present an Ethernet adapter are reported as Ethernet.
func networkTransport(route networkInterface) string {
	switch {
	case route.Type == ifTypeIEEE80211 || route.PhysicalMedium == ndisMediumNative80211 || route.PhysicalMedium == ndisMediumWirelessLAN:
		return "wifi"
	case route.Type == ifTypeWWANPP || route.Type == ifTypeWWANPP2 || route.PhysicalMedium == ndisMediumWirelessWAN:
		return "cellular"
	case route.Type == ifTypePPP || route.Type == ifTypeTunnel || route.Type == ifTypePropVirtual:
		return "vpn"
	case route.Type == ifTypeEthernet:
		return "ethernet"
	default:
		return "other"
	}
}

type networkOutcome struct {
	result network.Result
	err    error
}

// networkService runs read off the window thread and posts exactly one
// answer. A read that outlives timeout answers errNetworkTimeout; its late
// result is discarded.
func networkService(post func(func()), read func() (network.Result, error), timeout time.Duration) func(func(network.Result, error)) {
	return func(answer func(network.Result, error)) {
		go func() {
			done := make(chan networkOutcome, 1)
			go func() {
				result, err := read()
				done <- networkOutcome{result, err}
			}()
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			outcome := networkOutcome{err: errNetworkTimeout}
			select {
			case outcome = <-done:
			case <-timer.C:
			}
			post(func() { answer(outcome.result, outcome.err) })
		}()
	}
}
