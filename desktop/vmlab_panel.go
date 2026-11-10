//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// panelCall makes one request to the panel this client is signed in to, as
// the signed-in user (the gateway's session), with a JSON body and answer.
// Scenarios use it to enroll machines, install software and build clusters.
func panelCall(ctx context.Context, gateway *Gateway, method, path string, in, out any) error {
	if gateway == nil || gateway.origin == "" {
		return errors.New("this window is not connected to a panel; open the lab from a panel window")
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, gateway.origin+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	request.AddCookie(&http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
	response, err := (&http.Client{}).Do(request)
	if err != nil {
		return fmt.Errorf("the panel did not answer: %w", err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	var problem struct {
		Error   string `json:"error"`
		Message string `json:"message"`
		Success *bool  `json:"success"`
	}
	_ = json.Unmarshal(data, &problem)
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return errors.New("the panel session has ended; sign in to the panel again")
	case response.StatusCode == http.StatusForbidden:
		return errors.New("this needs a panel administrator")
	case response.StatusCode >= 300:
		text := problem.Error
		if text == "" {
			text = problem.Message
		}
		if text == "" {
			text = http.StatusText(response.StatusCode)
		}
		return fmt.Errorf("the panel refused %s %s: %s", method, path, text)
	case problem.Success != nil && !*problem.Success:
		text := problem.Message
		if text == "" {
			text = problem.Error
		}
		return fmt.Errorf("the panel refused %s %s: %s", method, path, text)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("the panel's answer to %s was not understood: %w", path, err)
		}
	}
	return nil
}
