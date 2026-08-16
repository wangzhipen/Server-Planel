//go:build windows

package main

import (
	"context"
	"sync"

	"golang.org/x/sys/windows/svc"
)

func runWindowsService(run func(context.Context) error) (bool, error) {
	interactive, err := svc.IsAnInteractiveSession()
	if err != nil || interactive {
		return false, err
	}
	return true, svc.Run("ServerPanelV4Agent", &agentService{run: run})
}

type agentService struct{ run func(context.Context) error }

func (s *agentService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	status <- svc.Status{State: svc.StartPending, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	var wg sync.WaitGroup
	var runErr error
	wg.Add(1)
	go func() { defer wg.Done(); runErr = s.run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for request := range requests {
		switch request.Cmd {
		case svc.Interrogate:
			status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			cancel()
			wg.Wait()
			if runErr != nil {
				return false, 1
			}
			return false, 0
		}
	}
	cancel()
	wg.Wait()
	return false, 0
}
