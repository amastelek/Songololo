//go:build windows

package main

// Songololo fork: the agent is its own Windows service, set up by install-agent.ps1 from
// the hub. Nothing else (NSSM, Scoop, WinGet) is needed.
//
//	songololo-agent service install -k KEY -t TOKEN -u URL -l PORT [--replace] [--no-firewall]
//	songololo-agent service uninstall
//	songololo-agent service run            (by the service manager)

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent"
	"github.com/henrygd/beszel/agent/hostfw"
	"github.com/henrygd/beszel/agent/nettrace"
	"github.com/henrygd/beszel/agent/selfupdate"
	"github.com/spf13/pflag"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceName  = "songololo-agent"
	upstreamName = "beszel-agent"
	folderName   = "Songololo Agent"
	maxLog       = 5 << 20
	stopTimeout  = 30 * time.Second
)

type servicePaths struct{ bin, exe, data, env, log string }

func paths() (p servicePaths, err error) {
	// the 64-bit folder, also when started from a 32-bit PowerShell
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return p, err
	}
	data, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return p, err
	}
	p.bin = filepath.Join(programs, folderName)
	p.exe = filepath.Join(p.bin, "songololo-agent.exe")
	p.data = filepath.Join(data, folderName)
	p.env = filepath.Join(p.data, "agent.env")
	p.log = filepath.Join(p.data, "agent.log")
	return p, nil
}

func handleService(args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	p, err := paths()
	if err != nil {
		return err
	}
	switch cmd {
	case "run":
		return runService(p)
	case "install":
		return installService(p, args)
	case "uninstall":
		return uninstallService(p)
	}
	return errors.New("use: service install, service uninstall")
}

// ---------------------------------------------------------------- running

type service struct {
	p   servicePaths
	log *logFile
}

func runService(p servicePaths) error {
	w, err := openLog(p.log)
	if err != nil {
		return err
	}
	if err := svc.Run(serviceName, &service{p, w}); err != nil {
		return fmt.Errorf("this is for the Windows service manager; use Start-Service %s: %w", serviceName, err)
	}
	return nil
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	log.SetOutput(s.log)
	selfupdate.AsService = true
	selfupdate.Cleanup()
	log.Printf("Songololo agent %s starting", beszel.Version)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		if err := loadSettings(s.p.env); err != nil {
			done <- fmt.Errorf("settings: %w", err)
			return
		}
		done <- runAgent(ctx, &cmdOptions{})
	}()
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case err := <-done:
			// it only ends by itself when something is wrong; the recovery action starts it again
			log.Print("Agent stopped: ", err)
			return true, 1
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
				}
				log.Print("Songololo agent stopped")
				return false, 0
			}
		}
	}
}

// logFile keeps the log and one older one. Go's own crash messages go into it too.
type logFile struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func openLog(path string) (*logFile, error) {
	l := &logFile{path: path}
	return l, l.open()
}

func (l *logFile) open() error {
	if st, err := os.Stat(l.path); err == nil && st.Size() > maxLog {
		_ = os.Remove(l.path + ".1")
		_ = os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if st, err := f.Stat(); err == nil {
		l.size = st.Size()
	}
	l.f = f
	os.Stderr, os.Stdout = f, f
	return windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
}

func (l *logFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > maxLog {
		old := l.f
		_ = old.Close()
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}

// ---------------------------------------------------------------- installing

func needAdmin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("run this as administrator")
	}
	return nil
}

func installService(p servicePaths, args []string) error {
	fs := pflag.NewFlagSet("service install", pflag.ContinueOnError)
	key := fs.StringP("key", "k", "", "hub public key")
	token := fs.StringP("token", "t", "", "system or universal token")
	hub := fs.StringP("url", "u", "", "hub URL")
	listen := fs.StringP("listen", "l", "45876", "port to listen on as fallback")
	replace := fs.Bool("replace", false, "stop and disable the beszel-agent service")
	noFirewall := fs.Bool("no-firewall", false, "leave the Windows firewall alone")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := needAdmin(); err != nil {
		return err
	}
	if _, err := parseKeyOrFile(*key); err != nil {
		return fmt.Errorf("the hub's public key: %w", err)
	}
	if !strings.HasPrefix(*hub, "http://") && !strings.HasPrefix(*hub, "https://") {
		return errors.New("missing or invalid hub URL")
	}
	for _, s := range []string{*key, *token, *hub, *listen} {
		if strings.ContainsAny(s, "\"\r\n") {
			return errors.New("the settings can't have quotes or line breaks")
		}
	}

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("service manager: %w", err)
	}
	defer m.Disconnect()
	if err := handleUpstream(m, *replace); err != nil {
		return err
	}
	s, err := m.OpenService(serviceName)
	installed := err == nil
	if err := secureFolder(p.data, installed); err != nil {
		return err
	}
	if installed {
		fmt.Println("Stopping the installed agent ...")
		if err := stop(s); err != nil {
			s.Close()
			return err
		}
	}

	if err := os.MkdirAll(p.bin, 0o755); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := installFile(self, p.exe); err != nil {
		return err
	}
	// the tools that the install script put next to this program
	for _, tool := range []string{"fastfetch.exe", "speedtest.exe", "trip.exe", "cygwin1.dll", "iperf3.exe"} {
		from := filepath.Join(filepath.Dir(self), tool)
		if !fileExists(from) {
			continue
		}
		if err := installFile(from, filepath.Join(p.bin, tool)); err != nil {
			fmt.Printf("Warning: %s couldn't be installed: %v\n", tool, err)
		}
	}
	if !*noFirewall && fileExists(filepath.Join(p.bin, "trip.exe")) {
		if err := nettrace.AllowReplies(context.Background()); err != nil {
			fmt.Printf("Warning: traceroutes won't see the routers on the way, the firewall rules couldn't be added: %v\n", err)
		}
	}
	old, _ := os.ReadFile(p.env)
	set := []setting{
		{"KEY", *key}, {"TOKEN", *token}, {"HUB_URL", strings.TrimRight(*hub, "/")}, {"LISTEN", *listen}, {"DATA_DIR", filepath.Join(p.data, "data")},
	}
	if *noFirewall {
		set = append(set, setting{"FIREWALL", "false"})
	} else {
		set = append(set, setting{"FIREWALL", ""})
		if port := agent.PerfPort(settingOf(string(old), "PERF_PORT")); port != 0 {
			if err := hostfw.Allow(context.Background(), port, p.exe); err != nil {
				fmt.Printf("Warning: performance tests will go by way of the hub, the firewall rule couldn't be added: %v\n", err)
			} else {
				fmt.Printf("Opened TCP port %d in the Windows firewall for performance tests\n", port)
			}
		}
	}
	settings := writeSettings(string(old), set)
	if err := os.WriteFile(p.env, []byte(settings), 0o600); err != nil {
		return err
	}

	config := mgr.Config{
		StartType:   mgr.StartAutomatic,
		DisplayName: "Songololo agent",
		Description: "Sends this computer's monitoring data to the Songololo hub.",
	}
	if s == nil {
		if s, err = m.CreateService(serviceName, p.exe, config, "service", "run"); err != nil {
			return fmt.Errorf("creating the service: %w", err)
		}
	} else if err := setService(s, mgr.StartAutomatic, windows.ComposeCommandLine([]string{p.exe, "service", "run"})); err != nil {
		return fmt.Errorf("changing the service: %w", err)
	}
	defer s.Close()
	// started again after a crash, and after "Update agent" in the hub
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 5 * time.Second}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{restart, restart, restart}, 24*3600); err != nil {
		fmt.Println("Warning: Windows won't start the agent again by itself after an update or a crash:", err)
	} else if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		fmt.Println("Warning: Windows may not start the agent again by itself after an error:", err)
	}

	from := int64(0)
	if st, err := os.Stat(p.log); err == nil {
		from = st.Size()
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("starting the service: %w", err)
	}
	// still there after a few seconds?
	for range 8 {
		time.Sleep(500 * time.Millisecond)
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == svc.Stopped {
			fmt.Println(tail(p.log, from))
			return errors.New("the agent did not start")
		}
	}
	fmt.Printf("Songololo agent %s is running and connecting to %s\n", beszel.Version, *hub)
	fmt.Printf("Settings: %s\nLog:      %s\n", p.env, p.log)
	noteUpstream(m)
	return nil
}

// noteUpstream says that the upstream agent is still here, where it is seen: at the end.
func noteUpstream(m *mgr.Mgr) {
	s, err := m.OpenService(upstreamName)
	if err != nil {
		return
	}
	defer s.Close()
	if c, err := s.Config(); err == nil && c.StartType == mgr.StartDisabled {
		return
	}
	state := "is still installed"
	if st, err := s.Query(); err == nil && st.State == svc.Running {
		state = "is still running, so two agents report this computer"
	}
	fmt.Printf("\nWARNING: the old Beszel agent %s (service %s).\n", state, upstreamName)
	fmt.Println("         Run the install command again with -Replace to switch it off.")
}

// handleUpstream stops an upstream agent when it is to be replaced.
func handleUpstream(m *mgr.Mgr, replace bool) error {
	s, err := m.OpenService(upstreamName)
	if err != nil {
		return nil
	}
	defer s.Close()
	if c, err := s.Config(); err == nil && c.StartType == mgr.StartDisabled {
		return nil
	}
	if !replace {
		return nil // noteUpstream says so at the end
	}
	fmt.Println("Stopping and disabling beszel-agent ...")
	if err := stop(s); err != nil {
		return err
	}
	return setService(s, mgr.StartDisabled, "")
}

// setService changes how a service starts, and its command line unless that is empty.
func setService(s *mgr.Service, start uint32, command string) error {
	var c *uint16
	if command != "" {
		var err error
		if c, err = windows.UTF16PtrFromString(command); err != nil {
			return err
		}
	}
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE, c, nil, nil, nil, nil, nil, nil)
}

func stop(s *mgr.Service) error {
	deadline := time.Now().Add(stopTimeout)
	for sent := false; ; time.Sleep(300 * time.Millisecond) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == svc.Stopped {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the service doesn't stop")
		}
		if !sent && st.State != svc.StopPending {
			_, err = s.Control(svc.Stop)
			sent = err == nil
		}
	}
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// installFile copies a program. Just after a stop the old one can still be in use.
func installFile(src, dest string) error {
	if a, err := os.Stat(src); err == nil {
		if b, err := os.Stat(dest); err == nil && os.SameFile(a, b) {
			return nil // run from where it is installed
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dest + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	for range 40 {
		if err = os.Rename(tmp, dest); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// secureFolder makes the data folder one that only administrators and the system can read:
// it holds the token. Any user may make folders in ProgramData, so one that is there
// already must belong to them, unless the agent is installed.
func secureFolder(dir string, installed bool) error {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(dir); err == nil {
		sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		owner, _, err := sd.Owner()
		if err != nil {
			return err
		}
		if !st.IsDir() || !(installed || owner.Equals(admins) || owner.Equals(system)) {
			return fmt.Errorf("%s was made by another user; check and delete it, then run this again", dir)
		}
	} else if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, admins, nil, dacl, nil)
}

func tail(path string, from int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		from = max(min(from, st.Size()), st.Size()-4096, 0)
	}
	_, _ = f.Seek(from, io.SeekStart)
	b, _ := io.ReadAll(f)
	return strings.TrimSpace(string(b))
}

func uninstallService(p servicePaths) error {
	if err := needAdmin(); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	nettrace.ForbidReplies(context.Background())
	hostfw.Forbid(context.Background())
	if s, err := m.OpenService(serviceName); err == nil {
		defer s.Close()
		if err := stop(s); err != nil {
			return err
		}
		if err := s.Delete(); err != nil {
			return err
		}
	}
	for range 20 {
		if err = os.RemoveAll(p.data); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond) // the log is still open
	}
	if err != nil {
		return err
	}
	fmt.Println("The Songololo agent service, its settings and its data are removed.")
	return nil
}
