//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

func (l *Lab) hasForward(id string, hostPort int) bool {
	vm, err := l.machine(id)
	if err != nil {
		return false
	}
	for _, forward := range vm.Forwards {
		if forward.Proto == "tcp" && forward.HostPort == hostPort {
			return true
		}
	}
	return false
}

// retryScenario continues a failed scenario whose machines were all made:
// it starts those that are off, waits for them, and does the panel's part
// again. Steps already done in the panel are noticed and skipped.
func (l *Lab) retryScenario(id string, gateway *Gateway) (*labJob, error) {
	var run labScenarioRun
	found := false
	for _, candidate := range l.scenarioRuns() {
		if candidate.ID == id {
			run, found = candidate, true
		}
	}
	switch {
	case !found:
		return nil, errors.New("no such scenario")
	case run.State != "failed":
		return nil, errors.New("only a failed scenario can be retried")
	}
	scenario, ok := labScenarioByID(run.Scenario)
	if !ok {
		return nil, errors.New("choose a scenario from the list")
	}
	if len(run.Machines) != len(run.Names) {
		return nil, errors.New("not all of the scenario's machines were made; remove it and build it again")
	}
	for _, machine := range run.Machines {
		if _, err := l.machine(machine); err != nil {
			return nil, errors.New("some of the scenario's machines are gone; remove it and build it again")
		}
	}
	l.updateRun(run.ID, func(saved *labScenarioRun) { saved.State, saved.Error = "running", "" })
	job, err := l.startJob("scenario", "scenario:"+run.ID, "Retrying "+scenario.NameEn, func(ctx context.Context, job *labJob) error {
		step := func(progress float64, message string) {
			l.report(job, progress, message)
			l.updateRun(run.ID, func(saved *labScenarioRun) { saved.Step = message })
		}
		err := func() error {
			for index, machine := range run.Machines {
				vm, err := l.machine(machine)
				if err != nil {
					return err
				}
				if l.status(vm) == "paused" {
					_, _ = qmp(vm.QMPPort, "cont", nil)
				}
				if !l.running(vm) {
					step(0.1+0.1*float64(index)/float64(len(run.Machines)), "Starting "+vm.Name)
					if err := l.start(vm.ID); err != nil {
						return fmt.Errorf("%s: %w", vm.Name, err)
					}
				}
			}
			for _, machine := range run.Machines {
				vm, _ := l.machine(machine)
				step(0.3, "Waiting for "+vm.Name)
				if err := l.checkOnMachine(ctx, machine, "echo ok", "ok", "SSH does not answer"); err != nil {
					return err
				}
			}
			return l.finishScenario(ctx, step, scenario, &run, gateway)
		}()
		if err == nil {
			l.report(job, 1, scenario.NameEn+" "+run.Prefix+" is ready")
		}
		l.updateRun(run.ID, func(saved *labScenarioRun) {
			saved.ClusterID, saved.Finished = run.ClusterID, time.Now()
			if err != nil {
				saved.State, saved.Error = "failed", err.Error()
			} else {
				saved.State, saved.Step, saved.Error = "done", "", ""
			}
		})
		return err
	})
	if err != nil {
		l.updateRun(run.ID, func(saved *labScenarioRun) { saved.State, saved.Error = "failed", run.Error })
		return nil, err
	}
	l.updateRun(run.ID, func(saved *labScenarioRun) { saved.JobID = job.ID })
	return job, nil
}
