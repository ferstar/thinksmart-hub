package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type wifiNetwork struct {
	ssid, security, profile string
	signal                  int
	active                  bool
}

type bluetoothDevice struct {
	address, name     string
	paired, connected bool
}

type radioStatus struct {
	wifiDevice, ip string
	wifi           []wifiNetwork
	wifiErr        string
	bt             []bluetoothDevice
	btPower        bool
	btErr          string
}

func radioCommand(ctx context.Context, input, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TERM=dumb")
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func nm(ctx context.Context, args ...string) (string, error) {
	return radioCommand(ctx, "", "nmcli", args...)
}

func bt(ctx context.Context, args ...string) (string, error) {
	return radioCommand(ctx, "", "bluetoothctl", args...)
}

func nmFields(line string) []string {
	fields := []string{""}
	var field strings.Builder
	escaped := false
	for _, char := range line {
		switch {
		case escaped:
			field.WriteRune(char)
			escaped = false
		case char == '\\':
			escaped = true
		case char == ':':
			fields[len(fields)-1] = field.String()
			fields = append(fields, "")
			field.Reset()
		default:
			field.WriteRune(char)
		}
	}
	fields[len(fields)-1] = field.String()
	return fields
}

func readWiFi(ctx context.Context, status *radioStatus) {
	output, err := nm(ctx, "-t", "-f", "DEVICE,TYPE,STATE", "device", "status")
	if err != nil {
		status.wifiErr = "无法读取 Wi-Fi 状态"
		return
	}
	for _, line := range strings.Split(output, "\n") {
		fields := nmFields(line)
		if len(fields) != 3 || fields[1] != "wifi" {
			continue
		}
		status.wifiDevice = fields[0]
		if fields[2] == "connected" {
			break
		}
	}
	if status.wifiDevice == "" {
		status.wifiErr = "未检测到 Wi-Fi 网卡"
		return
	}
	ip, _ := nm(ctx, "-g", "IP4.ADDRESS,IP6.ADDRESS", "device", "show", status.wifiDevice)
	for _, address := range strings.Fields(ip) {
		address = strings.ReplaceAll(address, "\\:", ":")
		if !strings.HasPrefix(address, "fe80:") {
			status.ip = strings.SplitN(address, "/", 2)[0]
			break
		}
	}
	profiles := make(map[string]string)
	output, _ = nm(ctx, "-t", "-f", "UUID,TYPE", "connection", "show")
	for _, line := range strings.Split(output, "\n") {
		fields := nmFields(line)
		if len(fields) == 2 && fields[1] == "802-11-wireless" {
			ssid, err := nm(ctx, "-g", "802-11-wireless.ssid", "connection", "show", "uuid", fields[0])
			if err == nil {
				profiles[strings.TrimSuffix(ssid, "\n")] = fields[0]
			}
		}
	}
	output, err = nm(ctx, "-t", "-f", "IN-USE,SSID,SIGNAL,SECURITY", "device", "wifi", "list", "ifname", status.wifiDevice, "--rescan", "no")
	if err != nil {
		status.wifiErr = "无法读取 Wi-Fi 列表"
		return
	}
	networks := make(map[string]wifiNetwork)
	for _, line := range strings.Split(output, "\n") {
		fields := nmFields(line)
		if len(fields) != 4 || fields[1] == "" {
			continue
		}
		signal, _ := strconv.Atoi(fields[2])
		network := wifiNetwork{fields[1], fields[3], profiles[fields[1]], signal, fields[0] == "*"}
		previous, found := networks[network.ssid]
		if !found || network.active || (!previous.active && network.signal > previous.signal) {
			networks[network.ssid] = network
		}
	}
	for ssid, profile := range profiles {
		if _, found := networks[ssid]; !found {
			networks[ssid] = wifiNetwork{ssid: ssid, profile: profile, signal: -1}
		}
	}
	for _, network := range networks {
		status.wifi = append(status.wifi, network)
	}
	sort.Slice(status.wifi, func(first, second int) bool {
		a, b := status.wifi[first], status.wifi[second]
		if a.active != b.active {
			return a.active
		}
		if a.signal != b.signal {
			return a.signal > b.signal
		}
		return a.ssid < b.ssid
	})
}

var bluetoothAddress = regexp.MustCompile(`(?i)^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func readBluetooth(ctx context.Context, status *radioStatus) {
	output, err := bt(ctx, "show")
	if err != nil || !strings.Contains(output, "Powered:") {
		status.btErr = "无法读取蓝牙适配器"
		return
	}
	status.btPower = strings.Contains(output, "Powered: yes")
	devices := make(map[string]bluetoothDevice)
	for _, filter := range []string{"", "Paired", "Connected"} {
		args := []string{"devices"}
		if filter != "" {
			args = append(args, filter)
		}
		output, err := bt(ctx, args...)
		if err != nil {
			status.btErr = "无法读取完整蓝牙设备列表"
			continue
		}
		for _, line := range strings.Split(output, "\n") {
			head, name, _ := strings.Cut(strings.TrimPrefix(line, "Device "), " ")
			if !strings.HasPrefix(line, "Device ") || !bluetoothAddress.MatchString(head) {
				continue
			}
			device := devices[head]
			device.address, device.name = head, name
			device.paired = device.paired || filter == "Paired"
			device.connected = device.connected || filter == "Connected"
			devices[head] = device
		}
	}
	for _, device := range devices {
		status.bt = append(status.bt, device)
	}
	sort.Slice(status.bt, func(first, second int) bool {
		a, b := status.bt[first], status.bt[second]
		if a.connected != b.connected {
			return a.connected
		}
		if a.paired != b.paired {
			return a.paired
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.address < b.address
	})
}

func connectWiFi(ctx context.Context, device string, network wifiNetwork, password string) error {
	if network.profile != "" {
		_, err := nm(ctx, "-w", "25", "connection", "up", "uuid", network.profile, "ifname", device)
		return err
	}
	args := []string{"-w", "25", "device", "wifi", "connect", network.ssid, "ifname", device, "private", "yes"}
	if password != "" {
		args = append([]string{"--ask"}, args...)
	}
	_, err := radioCommand(ctx, password+"\n", "nmcli", args...)
	return err
}

func bluetoothAction(ctx context.Context, action, target string) error {
	args := []string{"--timeout", "12"}
	if action == "power" {
		args = nil
	}
	if action == "pair" {
		args = append(args, "--agent", "NoInputNoOutput")
	}
	output, err := bt(ctx, append(args, action, target)...)
	if err != nil {
		return err
	}
	for _, failure := range []string{"Failed", "not available", "No default controller", "not connected"} {
		if strings.Contains(output, failure) {
			return errors.New("bluetooth action failed")
		}
	}
	return nil
}

func scanBluetooth(ctx context.Context) error {
	output, _ := bt(ctx, "--timeout", "6", "scan", "on")
	if !strings.Contains(output, "Discovery started") {
		return errors.New("Bluetooth discovery failed")
	}
	return nil
}

func readRadios() radioStatus {
	var status radioStatus
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	readWiFi(ctx, &status)
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	readBluetooth(ctx, &status)
	return status
}
