//go:build windows

package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"
)

// Windows services in the place of systemd's (fork addition). Listed are those that run and
// those that start with Windows. One that starts with Windows and stopped with an error is
// failed; one that stopped by itself without an error has done its work.

const servicesInterval = 10 * time.Minute

type systemdManager struct {
	sync.Mutex
	services      map[string]*systemd.Service // by service name
	hasFreshStats bool
	logsEnabled   bool
	patterns      []string // SERVICE_PATTERNS, lower case; empty means all
}

func newSystemdManager() (*systemdManager, error) {
	if skip, _ := utils.GetEnv("SKIP_SYSTEMD"); skip == "true" {
		return nil, nil
	}
	sm := &systemdManager{services: map[string]*systemd.Service{}}
	if env, _ := utils.GetEnv("SERVICE_PATTERNS"); env != "" {
		for p := range strings.SplitSeq(env, ",") {
			if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
				sm.patterns = append(sm.patterns, p)
			}
		}
	}
	if err := sm.refresh(); err != nil {
		return nil, err
	}
	go func() {
		for {
			time.Sleep(servicesInterval)
			if err := sm.refresh(); err != nil {
				slog.Warn("Windows services", "err", err)
			}
		}
	}()
	return sm, nil
}

func (sm *systemdManager) getServiceStatsCount() int {
	sm.Lock()
	defer sm.Unlock()
	return len(sm.services)
}

func (sm *systemdManager) getFailedServiceCount() (count uint16) {
	sm.Lock()
	defer sm.Unlock()
	for _, s := range sm.services {
		if s.State == systemd.StatusFailed {
			count++
		}
	}
	return count
}

func (sm *systemdManager) getServiceStats(_ any, _ bool) []*systemd.Service {
	sm.Lock()
	defer sm.Unlock()
	list := make([]*systemd.Service, 0, len(sm.services))
	for _, s := range sm.services {
		c := *s
		list = append(list, &c)
	}
	sm.hasFreshStats = false
	return list
}

type winService struct {
	name, display string
	status        windows.SERVICE_STATUS_PROCESS
}

// winServices lists the services. It asks for no more than the right to list them, which any
// account has.
func winServices(scm windows.Handle) ([]winService, error) {
	size := uint32(256 * 1024)
	for {
		buf := make([]byte, size)
		var needed, count uint32
		err := windows.EnumServicesStatusEx(scm, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_STATE_ALL,
			&buf[0], uint32(len(buf)), &needed, &count, nil, nil)
		if errors.Is(err, windows.ERROR_MORE_DATA) && size < 16<<20 {
			size += needed + 64*1024
			continue
		}
		if err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, nil
		}
		list := make([]winService, 0, count)
		for _, e := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), count) {
			list = append(list, winService{windows.UTF16PtrToString(e.ServiceName), windows.UTF16PtrToString(e.DisplayName), e.ServiceStatusProcess})
		}
		return list, nil
	}
}

type winServiceConfig struct {
	start       uint32
	triggered   bool // Windows starts it on an event, so it isn't expected to run
	delayed     bool
	path        string
	account     string
	description string
}

func queryWinService(scm windows.Handle, name string) (c winServiceConfig, err error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return c, err
	}
	h, err := windows.OpenService(scm, ptr, windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return c, err
	}
	defer windows.CloseServiceHandle(h)
	size := uint32(8 * 1024) // the largest there is
	buf := make([]byte, size)
	if err := windows.QueryServiceConfig(h, (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0])), size, &size); err != nil {
		return c, err
	}
	q := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0]))
	c.start, c.path, c.account = q.StartType, windows.UTF16PtrToString(q.BinaryPathName), windows.UTF16PtrToString(q.ServiceStartName)
	level := func(l uint32) bool {
		clear(buf)
		var needed uint32
		return windows.QueryServiceConfig2(h, l, &buf[0], uint32(len(buf)), &needed) == nil
	}
	if level(windows.SERVICE_CONFIG_TRIGGER_INFO) {
		c.triggered = *(*uint32)(unsafe.Pointer(&buf[0])) > 0
	}
	if level(windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO) {
		c.delayed = *(*uint32)(unsafe.Pointer(&buf[0])) != 0
	}
	if level(windows.SERVICE_CONFIG_DESCRIPTION) {
		if d := (*windows.SERVICE_DESCRIPTION)(unsafe.Pointer(&buf[0])).Description; d != nil {
			c.description = windows.UTF16PtrToString(d)
		}
	}
	return c, nil
}

// winServiceState says how a service is doing, and whether to list it.
func winServiceState(st windows.SERVICE_STATUS_PROCESS, c winServiceConfig) (state systemd.ServiceState, sub systemd.ServiceSubState, listed bool) {
	switch st.CurrentState {
	case windows.SERVICE_RUNNING, windows.SERVICE_PAUSED, windows.SERVICE_PAUSE_PENDING:
		return systemd.StatusActive, systemd.SubStateRunning, true
	case windows.SERVICE_START_PENDING, windows.SERVICE_CONTINUE_PENDING:
		return systemd.StatusActivating, systemd.SubStateUnknown, true
	case windows.SERVICE_STOP_PENDING:
		return systemd.StatusDeactivating, systemd.SubStateUnknown, true
	}
	if c.start != windows.SERVICE_AUTO_START || c.triggered {
		return systemd.StatusInactive, systemd.SubStateDead, false
	}
	switch windows.Errno(st.Win32ExitCode) {
	case 0:
		return systemd.StatusInactive, systemd.SubStateExited, true
	case windows.ERROR_SERVICE_NEVER_STARTED:
		return systemd.StatusInactive, systemd.SubStateDead, true
	}
	return systemd.StatusFailed, systemd.SubStateFailed, true
}

func openServices() (windows.Handle, error) {
	return windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
}

func (sm *systemdManager) wanted(s winService) bool {
	if len(sm.patterns) == 0 {
		return true
	}
	for _, p := range sm.patterns {
		for _, n := range []string{s.name, s.display} {
			if ok, _ := path.Match(p, strings.ToLower(n)); ok {
				return true
			}
		}
	}
	return false
}

func (sm *systemdManager) refresh() error {
	scm, err := openServices()
	if err != nil {
		return fmt.Errorf("service control manager: %w", err)
	}
	defer windows.CloseServiceHandle(scm)
	list, err := winServices(scm)
	if err != nil {
		return fmt.Errorf("list services: %w", err)
	}
	inProcess, shown := map[uint32]int{}, map[string]int{}
	for _, s := range list {
		inProcess[s.status.ProcessId]++
		shown[s.display]++
	}
	sm.Lock()
	defer sm.Unlock()
	found := make(map[string]*systemd.Service, len(list))
	for _, s := range list {
		if !sm.wanted(s) {
			continue
		}
		var c winServiceConfig
		if s.status.CurrentState == windows.SERVICE_STOPPED {
			if c, err = queryWinService(scm, s.name); err != nil {
				continue
			}
		}
		state, sub, listed := winServiceState(s.status, c)
		if !listed {
			continue
		}
		svc := sm.services[s.name]
		if svc == nil {
			svc = &systemd.Service{}
		}
		svc.Name, svc.State, svc.Sub, svc.Mem = s.display, state, sub, 0
		if s.display == "" || shown[s.display] > 1 {
			svc.Name = s.name
		}
		// what a process shared by several services uses can't be told apart
		var cpu uint64
		if pid := s.status.ProcessId; pid != 0 && inProcess[pid] == 1 {
			svc.Mem, cpu = processUse(pid)
			svc.MemPeak = max(svc.MemPeak, svc.Mem)
		}
		svc.UpdateCPUPercent(cpu)
		found[s.name] = svc
	}
	sm.services, sm.hasFreshStats = found, true
	return nil
}

// processUse returns the memory (bytes) and CPU time (ns) of a process, 0 if not known.
func processUse(pid uint32) (mem, cpu uint64) {
	p := &process.Process{Pid: int32(pid)}
	if m, err := p.MemoryInfo(); err == nil && m != nil {
		mem = m.RSS
	}
	if t, err := p.Times(); err == nil && t != nil {
		cpu = uint64((t.User + t.System) * 1e9)
	}
	return mem, cpu
}

func (sm *systemdManager) getServiceDetails(shown string) (systemd.ServiceDetails, error) {
	sm.Lock()
	name := ""
	for n, s := range sm.services {
		if s.Name == shown || n == shown {
			name = n
			break
		}
	}
	sm.Unlock()
	if name == "" {
		return nil, fmt.Errorf("service %q is not monitored", shown)
	}
	scm, err := openServices()
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(scm)
	c, err := queryWinService(scm, name)
	if err != nil {
		return nil, err
	}
	list, err := winServices(scm)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.name != name {
			continue
		}
		states := map[uint32]string{windows.SERVICE_RUNNING: "running", windows.SERVICE_STOPPED: "stopped", windows.SERVICE_PAUSED: "paused",
			windows.SERVICE_START_PENDING: "starting", windows.SERVICE_STOP_PENDING: "stopping", windows.SERVICE_PAUSE_PENDING: "pausing", windows.SERVICE_CONTINUE_PENDING: "resuming"}
		state, _, _ := winServiceState(s.status, c)
		active := map[systemd.ServiceState]string{systemd.StatusActive: "active", systemd.StatusInactive: "inactive", systemd.StatusFailed: "failed",
			systemd.StatusActivating: "activating", systemd.StatusDeactivating: "deactivating"}[state]
		start := map[uint32]string{windows.SERVICE_AUTO_START: "automatic", windows.SERVICE_DEMAND_START: "manual", windows.SERVICE_DISABLED: "disabled"}[c.start]
		if c.delayed && c.start == windows.SERVICE_AUTO_START {
			start += " (delayed)"
		}
		if c.triggered {
			start += " (trigger)"
		}
		description := c.description
		if description == "" {
			description = s.display
		}
		d := systemd.ServiceDetails{
			"Id": name, "Description": description, "LoadState": "service " + name, "ActiveState": active, "SubState": states[s.status.CurrentState],
			"UnitFileState": start, "FragmentPath": c.path, "MainPID": s.status.ProcessId, "Result": "account " + c.account,
		}
		if code := s.status.Win32ExitCode; s.status.CurrentState == windows.SERVICE_STOPPED && code != 0 {
			d["Result"] = fmt.Sprintf("error %d: %v", code, windows.Errno(code))
		}
		if pid := s.status.ProcessId; pid != 0 {
			if mem, cpu := processUse(pid); mem > 0 {
				d["MemoryCurrent"], d["CPUUsageNSec"] = mem, cpu
			}
		}
		return d, nil
	}
	return nil, fmt.Errorf("service %q not found", name)
}

func (sm *systemdManager) getServiceLogs(string) (string, error) {
	return "", errors.New("logs of Windows services are not available")
}
