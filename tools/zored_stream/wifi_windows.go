package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wlanConnected     = 1
	wlanRadioOpcode   = 4
	wlanCurrentOpcode = 7
	wlanRadioOn       = 1
	wlanRadioOff      = 2
	wlanMaxPHY        = 64
	wlanBSSAny        = 3
)

var (
	wlanAPI            = windows.NewLazySystemDLL("wlanapi.dll")
	wlanOpen           = wlanAPI.NewProc("WlanOpenHandle")
	wlanClose          = wlanAPI.NewProc("WlanCloseHandle")
	wlanEnum           = wlanAPI.NewProc("WlanEnumInterfaces")
	wlanFree           = wlanAPI.NewProc("WlanFreeMemory")
	wlanQuery          = wlanAPI.NewProc("WlanQueryInterface")
	wlanSet            = wlanAPI.NewProc("WlanSetInterface")
	wlanNetworks       = wlanAPI.NewProc("WlanGetAvailableNetworkList")
	wlanConnectProfile = wlanAPI.NewProc("WlanConnect")
	wlanChangeMu       sync.Mutex
)

type wlanInterface struct {
	id          windows.GUID
	description [256]uint16
	state       uint32
}

type wlanList[T any] struct {
	count, index uint32
	first        T
}

type wlanClient struct {
	handle uintptr
	id     windows.GUID
}

type wlanPhyRadio struct {
	index, software, hardware uint32
}

type wlanRadioState struct {
	count uint32
	phys  [wlanMaxPHY]wlanPhyRadio
}

type wlanSSID struct {
	length uint32
	bytes  [32]byte
}

func (s wlanSSID) name() string {
	return string(s.bytes[:min(s.length, uint32(len(s.bytes)))])
}

type wlanConnectionPrefix struct {
	state, mode uint32
	profile     [256]uint16
	ssid        wlanSSID
}

type wlanNetwork struct {
	profile     [256]uint16
	ssid        wlanSSID
	bssType     uint32
	bssCount    uint32
	connectable int32
	reason      uint32
	phyCount    uint32
	phys        [8]uint32
	morePHY     int32
	signal      uint32
	secure      int32
	auth        uint32
	cipher      uint32
	flags       uint32
	reserved    uint32
}

type wlanConnectionParams struct {
	mode    uint32
	profile *uint16
	ssid    *wlanSSID
	bssids  unsafe.Pointer
	bssType uint32
	flags   uint32
}

func wlanError(api string, code uintptr) error {
	return fmt.Errorf("%s: %w", api, syscall.Errno(code))
}

func withWLAN(fn func(wlanClient) error) error {
	var client wlanClient
	var version uint32
	if status, _, _ := wlanOpen.Call(2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&client.handle))); status != 0 {
		return wlanError("WlanOpenHandle", status)
	}
	defer wlanClose.Call(client.handle, 0)
	var data *wlanList[wlanInterface]
	if status, _, _ := wlanEnum.Call(client.handle, 0, uintptr(unsafe.Pointer(&data))); status != 0 {
		return wlanError("WlanEnumInterfaces", status)
	}
	defer wlanFree.Call(uintptr(unsafe.Pointer(data)))
	if data.count == 0 {
		return errors.New("wi-fi: no WLAN interface")
	}
	client.id = data.first.id
	for _, adapter := range unsafe.Slice(&data.first, data.count) {
		if adapter.state == wlanConnected {
			client.id = adapter.id
			break
		}
	}
	return fn(client)
}

func (client wlanClient) query(opcode uintptr) (unsafe.Pointer, uint32, error) {
	var size uint32
	var data unsafe.Pointer
	status, _, _ := wlanQuery.Call(client.handle, uintptr(unsafe.Pointer(&client.id)), opcode, 0,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), 0)
	if status != 0 {
		return nil, 0, wlanError("WlanQueryInterface", status)
	}
	return data, size, nil
}

func (client wlanClient) radios() ([]wlanPhyRadio, error) {
	data, size, err := client.query(wlanRadioOpcode)
	if err != nil {
		return nil, err
	}
	defer wlanFree.Call(uintptr(data))
	if size < 4 {
		return nil, errors.New("wi-fi: invalid WLAN radio state")
	}
	state := (*wlanRadioState)(data)
	radioSize := uint32(unsafe.Sizeof(wlanPhyRadio{}))
	if state.count == 0 || state.count > wlanMaxPHY || state.count > (size-4)/radioSize {
		return nil, errors.New("wi-fi: invalid WLAN radio count")
	}
	return append([]wlanPhyRadio(nil), state.phys[:state.count]...), nil
}

func wifiPower() (bool, error) {
	on := false
	err := withWLAN(func(client wlanClient) error {
		radios, err := client.radios()
		for _, radio := range radios {
			on = on || (radio.software == wlanRadioOn && radio.hardware == wlanRadioOn)
		}
		return err
	})
	return on, err
}

func (client wlanClient) setRadio(radio wlanPhyRadio) error {
	const radioSize = unsafe.Sizeof(wlanPhyRadio{})
	radio.hardware = 0
	status, _, _ := wlanSet.Call(client.handle, uintptr(unsafe.Pointer(&client.id)), wlanRadioOpcode,
		radioSize, uintptr(unsafe.Pointer(&radio)), 0)
	if status != 0 {
		return wlanError("WlanSetInterface radio state", status)
	}
	return nil
}

func wifiSetPower(on bool) error {
	if !wlanChangeMu.TryLock() {
		return errors.New("wi-fi: another change is in progress")
	}
	defer wlanChangeMu.Unlock()
	return withWLAN(func(client wlanClient) error {
		radios, err := client.radios()
		if err != nil {
			return err
		}
		target := uint32(wlanRadioOff)
		if on {
			target = wlanRadioOn
			hardwareOn := false
			for _, radio := range radios {
				hardwareOn = hardwareOn || radio.hardware == wlanRadioOn
			}
			if !hardwareOn {
				return errors.New("wi-fi: hardware radio is off")
			}
		}
		var changed []wlanPhyRadio
		for _, radio := range radios {
			if radio.software == target {
				continue
			}
			next := radio
			next.software = target
			if err := client.setRadio(next); err != nil {
				for _, previous := range changed {
					err = errors.Join(err, client.setRadio(previous))
				}
				return err
			}
			changed = append(changed, radio)
		}
		return nil
	})
}

func (client wlanClient) currentSSID() (string, error) {
	data, size, err := client.query(wlanCurrentOpcode)
	if errors.Is(err, windows.ERROR_INVALID_STATE) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer wlanFree.Call(uintptr(data))
	if uintptr(size) < unsafe.Sizeof(wlanConnectionPrefix{}) {
		return "", errors.New("wi-fi: invalid WLAN connection state")
	}
	connection := (*wlanConnectionPrefix)(data)
	if connection.state != wlanConnected {
		return "", nil
	}
	return connection.ssid.name(), nil
}

func wifiCurrent() (wifiLink, error) {
	var link wifiLink
	err := withWLAN(func(client wlanClient) error {
		var err error
		link.ssid, err = client.currentSSID()
		if err != nil {
			return err
		}
		if link.ssid == "" {
			link.association = wifiLinkDisconnected
			return nil
		}
		link.association = wifiLinkAssociated
		link.router, err = wlanIPv4Gateway(client.id)
		return err
	})
	return link, err
}

func wlanIPv4Gateway(id windows.GUID) (netip.Addr, error) {
	name := id.String()
	size := uint32(15_000)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		switch {
		case errors.Is(err, windows.ERROR_BUFFER_OVERFLOW):
			continue
		case err != nil:
			return netip.Addr{}, fmt.Errorf("wi-fi GetAdaptersAddresses: %w", err)
		}
		for adapter := first; adapter != nil; adapter = adapter.Next {
			if !strings.EqualFold(windows.BytePtrToString(adapter.AdapterName), name) {
				continue
			}
			for gateway := adapter.FirstGatewayAddress; gateway != nil; gateway = gateway.Next {
				if addr, ok := netip.AddrFromSlice(gateway.Address.IP().To4()); ok {
					return addr, nil
				}
			}
		}
		return netip.Addr{}, nil
	}
	return netip.Addr{}, errors.New("wi-fi: adapter addresses grew while reading")
}

type wlanSavedNetwork struct {
	ssid, profile string
}

func (client wlanClient) available() ([]wlanSavedNetwork, error) {
	var list *wlanList[wlanNetwork]
	status, _, _ := wlanNetworks.Call(client.handle, uintptr(unsafe.Pointer(&client.id)), 0, 0, uintptr(unsafe.Pointer(&list)))
	if status != 0 {
		return nil, wlanError("WlanGetAvailableNetworkList", status)
	}
	defer wlanFree.Call(uintptr(unsafe.Pointer(list)))
	var networks []wlanSavedNetwork
	seen := make(map[string]bool)
	for _, entry := range unsafe.Slice(&list.first, list.count) {
		ssid, profile := entry.ssid.name(), windows.UTF16ToString(entry.profile[:])
		if ssid == "" || profile == "" || entry.connectable == 0 || seen[ssid] {
			continue
		}
		networks = append(networks, wlanSavedNetwork{ssid: ssid, profile: profile})
		seen[ssid] = true
	}
	return networks, nil
}

func wifiMenuList() ([]string, error) {
	var list []string
	err := withWLAN(func(client wlanClient) error {
		networks, err := client.available()
		for _, network := range networks {
			list = append(list, network.ssid)
		}
		return err
	})
	return list, err
}

func (w *wifi) switchNetwork(ssid string) error {
	if w.vpnName != "" {
		return errors.New("wi-fi: Viscosity automation is unavailable on Windows")
	}
	if !wlanChangeMu.TryLock() {
		return errors.New("wi-fi: another change is in progress")
	}
	defer wlanChangeMu.Unlock()
	return withWLAN(func(client wlanClient) error {
		networks, err := client.available()
		if err != nil {
			return err
		}
		for _, network := range networks {
			if network.ssid == ssid {
				return client.join(network)
			}
		}
		return fmt.Errorf("wi-fi: no available saved profile for %q", ssid)
	})
}

func (client wlanClient) join(network wlanSavedNetwork) error {
	profile, err := windows.UTF16PtrFromString(network.profile)
	if err != nil {
		return err
	}
	params := wlanConnectionParams{profile: profile, bssType: wlanBSSAny}
	status, _, _ := wlanConnectProfile.Call(client.handle, uintptr(unsafe.Pointer(&client.id)),
		uintptr(unsafe.Pointer(&params)), 0)
	if status != 0 {
		return wlanError("WlanConnect", status)
	}
	deadline := time.Now().Add(wifiJoinFor)
	for time.Now().Before(deadline) {
		ssid, err := client.currentSSID()
		if err != nil {
			return err
		}
		if ssid == network.ssid {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("wi-fi: %q did not connect within %v", network.ssid, wifiJoinFor)
}

func vpnConnections() (map[string]string, error) {
	return nil, nil
}

func (w *wifi) poll() {
	on, err := wifiPower()
	if err != nil {
		log.Print(err)
		return
	}
	var link wifiLink
	if on {
		if link, err = wifiCurrent(); err != nil {
			log.Print(err)
		}
	}
	tunnel, err := vpnTunnel()
	if err != nil {
		log.Print(err)
	}
	w.mu.Lock()
	stale := tunnel != w.tunnel || w.vpn == "busy" || time.Since(w.vpnAt) >= vpnRereadEvery
	w.mu.Unlock()
	vpn := ""
	if stale {
		if vpn, err = vpnStatus(); err != nil {
			log.Print(err)
		}
	}
	w.mu.Lock()
	if stale {
		w.vpn, w.tunnel, w.vpnAt = vpn, tunnel, time.Now()
	}
	changed := link.ssid != w.ssid
	w.on, w.ssid, w.phone, w.link = on, link.ssid, link.phone(), link.association
	if link.ssid != "" && link.ssid == w.joining {
		w.joining = ""
	}
	w.publishLocked()
	w.mu.Unlock()
	if changed {
		go w.probe()
	}
}

func (w *wifi) probe() {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(wifiProbeURL)
	online := err == nil && resp.StatusCode == http.StatusOK
	if err == nil {
		resp.Body.Close()
	}
	w.mu.Lock()
	w.online = online
	w.publishLocked()
	w.mu.Unlock()
}

func (w *wifi) scan() {
	list, err := wifiMenuList()
	if err == nil {
		w.setList(list)
		return
	}
	log.Print(err)
	w.mu.Lock()
	w.loading = false
	if w.picking() {
		w.showLocked()
	}
	w.mu.Unlock()
	w.fail()
}
