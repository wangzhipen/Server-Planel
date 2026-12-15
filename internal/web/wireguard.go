package web

import (
	"context"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/wgadmin"
	"github.com/gin-gonic/gin"
)

// registerWireGuardRoutes manages WireGuard interfaces and their clients on
// a Linux host (internal/wgadmin). A new client's configuration is returned
// once and kept nowhere.
func registerWireGuardRoutes(group *gin.RouterGroup, exec func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error), auditing *audit.Service) {
	group.POST(generated.GinPath("wireguard"), func(c *gin.Context) {
		var input struct {
			Action    string               `json:"action"`
			Interface string               `json:"interface"`
			Create    wgadmin.NewInterface `json:"create"`
			Peer      wgadmin.NewPeer      `json:"peer"`
			PublicKey string               `json:"publicKey"`
			// Endpoint and DNS adopt an existing interface.
			Endpoint string `json:"endpoint"`
			DNS      string `json:"dns"`
		}
		principal, ok := adminInput(c, exec != nil, &input)
		if !ok {
			return
		}
		hostID := c.Param("hostId")
		user := hosts.User{ID: principal.ID, Role: principal.Role}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
		defer cancel()
		run := func(script string) (string, error) {
			result, err := exec(ctx, user, hostID, wrapRoot(script), 60*time.Second)
			return result.Output, err
		}
		status := func() (wgadmin.Status, error) {
			output, err := run(wgadmin.StatusScript())
			if err != nil {
				return wgadmin.Status{}, err
			}
			return wgadmin.ParseStatus(output), nil
		}
		var problem wgadmin.Problem
		switch input.Action {
		case "status":
			current, err := status()
			answer(c, gin.H{"status": current}, err)
		case "create":
			current, err := status()
			if err != nil {
				answer(c, nil, err)
				return
			}
			if !current.Installed {
				answer(c, nil, userProblem("主机上没有安装 WireGuard（可在应用商店安装）"))
				return
			}
			if err := input.Create.Check(current); errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			warnings, err := wireGuardChange(run(wgadmin.CreateScript(input.Create)))
			recordAdmin(c, auditing, principal, "wireguard.create", hostID, input.Create.Name+" "+input.Create.Address, err)
			answer(c, gin.H{"warnings": warnings}, err)
		case "up", "down", "restart", "delete":
			script, err := wgadmin.StateScript(input.Interface, input.Action)
			if errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			warnings, err := wireGuardChange(run(script))
			recordAdmin(c, auditing, principal, "wireguard."+input.Action, hostID, input.Interface, err)
			answer(c, gin.H{"warnings": warnings}, err)
		case "addPeer":
			current, err := status()
			if err != nil {
				answer(c, nil, err)
				return
			}
			iface, address, err := input.Peer.Check(current)
			if errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			output, err := run(wgadmin.AddPeerScript(iface, input.Peer, address))
			config, made := wgadmin.ClientConfig(output)
			if err == nil && !made {
				_, reason, _ := wgadmin.Outcome(output)
				err = userProblem(reason)
			}
			recordAdmin(c, auditing, principal, "wireguard.peer.add", hostID, iface.Name+" "+input.Peer.Name+" "+address.String(), err)
			answer(c, gin.H{"config": config}, err)
		case "adopt":
			script, err := wgadmin.AdoptScript(input.Interface, input.Endpoint, input.DNS)
			if errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			_, err = wireGuardChange(run(script))
			recordAdmin(c, auditing, principal, "wireguard.adopt", hostID, input.Interface+" "+input.Endpoint, err)
			answer(c, gin.H{}, err)
		case "removePeer":
			script, err := wgadmin.RemovePeerScript(input.Interface, input.PublicKey)
			if errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			_, err = wireGuardChange(run(script))
			recordAdmin(c, auditing, principal, "wireguard.peer.remove", hostID, input.Interface+" "+input.PublicKey, err)
			answer(c, gin.H{}, err)
		default:
			answer(c, nil, userProblem("invalid action"))
		}
	})
}

func wireGuardChange(output string, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	warnings, failure, ok := wgadmin.Outcome(output)
	if !ok {
		if failure == "" {
			failure = "主机没有完成这个操作"
		}
		return warnings, userProblem(failure)
	}
	return warnings, nil
}
