package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- the phone as a device ---------------------------------------------------

// The emulator is one device that lanes are sent to; so is a phone on the
// Wi-Fi. The dev client on the phone keeps one address, this machine's [device]
// port, where kitt's relay listens: it passes every connection on to the Metro
// of the lane the phone is sent. Sending another lane points the relay there and
// tells the app to reload through the Metro it still talks to, so it comes back
// on the new lane's bundle. The relay also sees whether the phone is there: the
// app holds a connection open while it runs.

// relayGrace is how long connections to the lane before stay open after a switch:
// long enough for the reload to reach the app through them.
const relayGrace = 3 * time.Second

// cmdPhoneRelay is the relay itself, started in the background by `phone use`.
// It ends when the state names another relay, or none.
func cmdPhoneRelay(port int) error {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	defer listener.Close()
	me := os.Getpid()

	var mu sync.Mutex
	open := map[net.Conn]int{} // the phone's side of each connection, by the Metro port it goes to
	target := func() (int, bool) {
		device := loadState().Device
		if device == nil || device.PID != me {
			return 0, false
		}
		return device.Target, true
	}
	record := func(addr string) {
		mu.Lock()
		count := len(open)
		mu.Unlock()
		_ = updateState(func(s *State) {
			if s.Device != nil && s.Device.PID == me {
				s.Device.Open = count
				if addr != "" {
					s.Device.Addr, s.Device.Seen = addr, time.Now()
				}
			}
		})
	}

	// The watch: a switch closes what still goes to the lane before, once the
	// reload had its moment; a relay the state no longer names ends.
	go func() {
		last, _ := target()
		for {
			time.Sleep(time.Second)
			now, mine := target()
			if !mine {
				listener.Close()
				return
			}
			if now == last {
				continue
			}
			old := last
			last = now
			time.AfterFunc(relayGrace, func() {
				mu.Lock()
				for conn, to := range open {
					if to == old {
						conn.Close()
					}
				}
				mu.Unlock()
			})
		}
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			return nil
		}
		to, mine := target()
		if !mine {
			conn.Close()
			return nil
		}
		go func(conn net.Conn, to int) {
			metro, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(to), 3*time.Second)
			if err != nil {
				conn.Close()
				return
			}
			mu.Lock()
			open[conn] = to
			mu.Unlock()
			host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
			record(host)

			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(metro, conn); done <- struct{}{} }()
			go func() { _, _ = io.Copy(conn, metro); done <- struct{}{} }()
			<-done
			conn.Close()
			metro.Close()

			mu.Lock()
			delete(open, conn)
			mu.Unlock()
			record("")
		}(conn, to)
	}
}

// relayRunning says whether the state's relay is alive and listening.
func relayRunning(device *DeviceState) bool {
	return device != nil && processAlive(device.PID) && listening(device.Port)
}

// startRelay starts the relay in the background, for the life of the machine's session.
func startRelay(port int) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe, "phone", "relay", "--port", strconv.Itoa(port))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

// phoneUse sends a lane to the phone: its Metro (and what its app talks to)
// running, the relay pointed at it, and the app told to reload.
func phoneUse(lane Lane, host string, hosted bool) (*DeviceState, []string, error) {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	expo := cfg.expo()
	if expo == nil {
		return nil, nil, fail("%s has no phone app", lane.Repo)
	}
	if host == "" {
		if host = lanHost(); host == "" {
			return nil, nil, fail("this machine has no address on a network: join the phone's Wi-Fi, or name the address with --host")
		}
	}
	// What the lane's app talks to is started with it: the phone has nothing else to reach.
	notes, _, err := upApps(lane, nil, false, false, hosted)
	if err != nil {
		return nil, notes, err
	}
	view, err := phone(lane, host, false, hosted)
	if err != nil {
		return nil, notes, err
	}
	notes = append(notes, view.Notes...)
	parsed, err := url.Parse(view.URL)
	if err != nil {
		return nil, notes, err
	}
	metro, _ := strconv.Atoi(parsed.Port())

	port := cfg.Device.port()
	before := loadState().Device
	if before != nil && before.Port != port && relayRunning(before) {
		// Another repo's relay, on another port: this one takes the phone.
		_ = updateState(func(s *State) { s.Device = nil })
		time.Sleep(1500 * time.Millisecond)
		before = nil
	}

	device := &DeviceState{
		Repo: lane.Repo, Lane: lane.key(), Name: lane.Name, Target: metro, Port: port, Host: host, At: time.Now(),
	}
	device.Link = fmt.Sprintf("http://%s:%d", host, port)
	if expo.Scheme != "" {
		device.Link = expo.Scheme + "://expo-development-client/?url=" + url.QueryEscape(device.Link)
	}
	if relayRunning(before) {
		device.PID, device.Open, device.Addr, device.Seen = before.PID, before.Open, before.Addr, before.Seen
	} else {
		if listening(port) {
			return nil, notes, fail("port %d is taken by something else: set [device] port in kitt.toml", port)
		}
		// The relay reads its target from the state: it is written before the relay starts.
		_ = updateState(func(s *State) { s.Device = device })
		pid, err := startRelay(port)
		if err != nil {
			return nil, notes, err
		}
		device.PID = pid
	}
	_ = updateState(func(s *State) { s.Device = device })
	for waited := 0; waited < 20 && !listening(port); waited++ {
		time.Sleep(250 * time.Millisecond)
	}
	if !listening(port) {
		return device, notes, fail("the relay did not start on %d", port)
	}
	if !answers(host, port) {
		notes = append(notes, fmt.Sprintf("port %d answers this machine only, not %s: let it through the firewall", port, host))
	}

	// The app still talks to the Metro before: the reload goes there, and comes back through the relay.
	if before != nil && before.Target != metro && before.Open > 0 {
		if err := metroReload(before.Target); err != nil {
			notes = append(notes, "the app was not told to reload ("+err.Error()+"): shake the phone, Reload")
		}
	}
	return device, notes, nil
}

// metroReload tells the apps connected to a Metro to reload: what pressing r in
// its terminal does, a broadcast on its message socket.
func metroReload(port int) error {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	fmt.Fprintf(conn, "GET /message HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", port, base64.StdEncoding.EncodeToString(nonce))
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.Contains(status, " 101 ") {
		return fail("Metro on %d has no message socket: %s", port, strings.TrimSpace(status))
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	// One masked text frame, as a client sends it.
	payload := []byte(`{"version":2,"method":"reload"}`)
	frame := []byte{0x81, 0x80 | byte(len(payload))}
	mask := make([]byte, 4)
	_, _ = rand.Read(mask)
	frame = append(frame, mask...)
	for i, b := range payload {
		frame = append(frame, b^mask[i%4])
	}
	if _, err := conn.Write(frame); err != nil {
		return err
	}
	time.Sleep(300 * time.Millisecond)
	return nil
}

// fromHere says whether the last connection came from this machine itself: an
// emulator reaches the relay through it, a phone never does.
func (d *DeviceState) fromHere() bool {
	ip := net.ParseIP(d.Addr)
	return d.Addr == d.Host || (ip != nil && ip.IsLoopback())
}

// phoneStatus is one line on the phone: where it is sent and whether it is there.
func phoneStatus(device *DeviceState) string {
	switch {
	case device == nil:
		return "no lane on the phone: kitt phone use <lane>"
	case !relayRunning(device):
		return fmt.Sprintf("phone → %s, but its relay is not running: kitt phone use %s", device.Name, device.Name)
	case device.Open > 0 && device.fromHere():
		return fmt.Sprintf("phone → %s  connected from this machine (the emulator?), not a phone: open http://%s:%d on the phone", device.Name, device.Host, device.Port)
	case device.Open > 0:
		return fmt.Sprintf("phone → %s  connected (%s)", device.Name, device.Addr)
	default:
		seen := "not seen yet"
		if !device.Seen.IsZero() {
			seen = "last seen " + ago(device.Seen)
		}
		return fmt.Sprintf("phone → %s  not connected (%s): open http://%s:%d in the dev client", device.Name, seen, device.Host, device.Port)
	}
}

// cmdPhoneDevice is `kitt phone use|status|off|relay`; it says whether it took the arguments.
func cmdPhoneDevice(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	rest, opts := flags(args[1:], "link", "hosted")
	switch args[0] {
	case "relay":
		port, _ := strconv.Atoi(opts["port"])
		if port == 0 {
			return true, fail("usage: kitt phone relay --port n")
		}
		return true, cmdPhoneRelay(port)
	case "status":
		fmt.Println(phoneStatus(loadState().Device))
		return true, nil
	case "off":
		device := loadState().Device
		_ = updateState(func(s *State) { s.Device = nil })
		if device != nil {
			fmt.Printf("the phone is off %s; its relay ends\n", device.Name)
		}
		return true, nil
	case "use":
		lane, err := findLane(strings.Join(rest, ""))
		if err != nil {
			return true, err
		}
		device, notes, err := phoneUse(lane, opts["host"], opts["hosted"] != "")
		if opts["link"] == "" {
			for _, note := range notes {
				fmt.Println("  " + strings.TrimSpace(note))
			}
		}
		if err != nil {
			return true, err
		}
		address := fmt.Sprintf("http://%s:%d", device.Host, device.Port)
		if opts["link"] != "" {
			// The last line, for the dashboard: whether the phone is there, then the link.
			fmt.Println(strconv.FormatBool(device.Open > 0))
			fmt.Println(device.Link)
			return true, nil
		}
		if device.Open > 0 {
			fmt.Printf("phone → %s  (it reloads on the lane's app)\n", lane.Name)
			return true, nil
		}
		fmt.Printf("phone → %s  %s\n\n%s\n\n", lane.Name, address, qr(device.Link))
		fmt.Println("  Open it once in the dev client: it keeps the address, and every lane sent to the phone comes there.")
		return true, nil
	}
	return false, nil
}
