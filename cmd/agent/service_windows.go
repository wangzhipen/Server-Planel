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
	openAgentLog("agent")
	return true, svc.Run("ServerPanelAgent", &agentService{run: run})
}

type agentService struct{ run func(context.Context) error }

func (s *agentService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	status <- svc.Status{State: svc.StartPending, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	var wg sync.WaitGroup
	var runErr error
	runDone := make(chan struct{})
	wg.Add(1)
	go func() { defer wg.Done(); defer close(runDone); runErr = s.run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case <-runDone:
			status <- svc.Status{State: svc.StopPending}
			if runErr != nil {
				return false, 1
			}
			return false, 0
		case request, ok := <-requests:
			if !ok {
				cancel()
				wg.Wait()
				return false, 0
			}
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
	}
}
