package objstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// OneDrive is a folder in a Microsoft OneDrive (personal, or work/school
// through Microsoft 365), reached through Microsoft Graph. The panel signs in
// with the owner's own app registration (a public client: a client ID and
// no secret) by the device-code flow and keeps only the refresh token.
//
// Graph needs an upload's size up front, while backups are streamed (and
// encrypted on the way), so a copy is first written to a temporary file on
// the panel host and uploaded from it when complete. An upload session only
// creates the file once every byte has arrived, so a cut upload leaves
// nothing behind.
type OneDrive struct {
	Auth   *OneDriveAuth
	Folder string
	// SpoolDir holds the temporary file of an upload (default: the system
	// temporary folder).
	SpoolDir string
}

var _ Store = OneDrive{}

const (
	OneDriveGlobal = "global"
	OneDriveChina  = "china" // operated by 21Vianet

	oneDriveScope      = "offline_access Files.ReadWrite"
	oneDriveChunk      = 32 * 320 << 10 // 10 MiB, a multiple of 320 KiB as Graph requires
	oneDriveSimpleSize = 4 << 20
)

// OneDriveAuth holds the sign-in of one target. It refreshes the access
// token when needed; Microsoft may hand out a new refresh token at the same
// time, which OnRotate is told about so it can be kept.
type OneDriveAuth struct {
	Cloud    string
	Tenant   string
	ClientID string
	OnRotate func(refreshToken string)
	Client   *http.Client

	// LoginURL and GraphURL replace the cloud's own addresses (tests).
	LoginURL, GraphURL string

	mu      sync.Mutex
	refresh string
	access  string
	expiry  time.Time
}

// NewOneDriveAuth starts from a stored refresh token.
func NewOneDriveAuth(cloud, tenant, clientID, refreshToken string) *OneDriveAuth {
	return &OneDriveAuth{Cloud: cloud, Tenant: tenant, ClientID: clientID, refresh: refreshToken}
}

// RefreshToken is the newest refresh token, to be stored after a test.
func (a *OneDriveAuth) RefreshToken() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refresh
}

func (a *OneDriveAuth) loginBase() string {
	if a.LoginURL != "" {
		return a.LoginURL
	}
	return oneDriveLogin(a.Cloud)
}

func (a *OneDriveAuth) graphBase() string {
	if a.GraphURL != "" {
		return a.GraphURL
	}
	if a.Cloud == OneDriveChina {
		return "https://microsoftgraph.chinacloudapi.cn/v1.0"
	}
	return "https://graph.microsoft.com/v1.0"
}

func oneDriveLogin(cloud string) string {
	if cloud == OneDriveChina {
		return "https://login.chinacloudapi.cn"
	}
	return "https://login.microsoftonline.com"
}

// ValidOneDriveSettings checks what a person types in before any sign-in.
func ValidOneDriveSettings(cloud, tenant, clientID string) error {
	if cloud != OneDriveGlobal && cloud != OneDriveChina {
		return fmt.Errorf("%w: OneDrive cloud must be global or china", ErrInvalid)
	}
	if !oneDriveTenant(tenant) {
		return fmt.Errorf("%w: the tenant is consumers, organizations, common, a tenant ID or a domain such as contoso.onmicrosoft.com", ErrInvalid)
	}
	if !oneDriveClientID(clientID) {
		return fmt.Errorf("%w: the application (client) ID looks like 00000000-0000-0000-0000-000000000000", ErrInvalid)
	}
	return nil
}

func oneDriveClientID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, char := range value {
		switch index {
		case 8, 13, 18, 23:
			if char != '-' {
				return false
			}
		default:
			if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F') {
				return false
			}
		}
	}
	return true
}

func oneDriveTenant(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '.') {
			return false
		}
	}
	return true
}

func oneDriveClient(client *http.Client, follow bool) *http.Client {
	if client != nil {
		if follow || client.CheckRedirect != nil {
			return client
		}
		copied := *client
		copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &copied
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           netguard.Dialer(30*time.Second, false).DialContext, // public Microsoft endpoints only
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	}
	out := &http.Client{Transport: transport}
	if !follow {
		out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return out
}

type oauthAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func postForm(ctx context.Context, client *http.Client, address string, form url.Values) (oauthAnswer, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthAnswer{}, 0, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		return oauthAnswer{}, 0, err
	}
	defer response.Body.Close()
	var answer oauthAnswer
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&answer); err != nil {
		return oauthAnswer{}, response.StatusCode, fmt.Errorf("Microsoft sign-in answered HTTP %d without a readable body", response.StatusCode)
	}
	return answer, response.StatusCode, nil
}

func oauthError(answer oauthAnswer) error {
	description := answer.Description
	if line, _, ok := strings.Cut(description, "\r\n"); ok {
		description = line
	}
	if len(description) > 300 {
		description = description[:300]
	}
	return fmt.Errorf("Microsoft sign-in: %s %s", answer.Error, description)
}

// ErrOneDriveSignIn means the stored sign-in no longer works (revoked,
// expired after 90 days unused, password changed): sign in again.
var ErrOneDriveSignIn = errors.New("the OneDrive sign-in has expired or was revoked; sign in again")

func (a *OneDriveAuth) token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.access != "" && time.Now().Before(a.expiry) {
		return a.access, nil
	}
	if a.refresh == "" {
		return "", ErrOneDriveSignIn
	}
	form := url.Values{"client_id": {a.ClientID}, "grant_type": {"refresh_token"}, "refresh_token": {a.refresh}, "scope": {oneDriveScope}}
	answer, status, err := postForm(ctx, oneDriveClient(a.Client, false), a.loginBase()+"/"+url.PathEscape(a.Tenant)+"/oauth2/v2.0/token", form)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || answer.AccessToken == "" {
		if answer.Error == "invalid_grant" || answer.Error == "interaction_required" {
			return "", fmt.Errorf("%w (%v)", ErrOneDriveSignIn, oauthError(answer))
		}
		return "", oauthError(answer)
	}
	a.access = answer.AccessToken
	lifetime := time.Duration(answer.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	a.expiry = time.Now().Add(lifetime - lifetime/10)
	if answer.RefreshToken != "" && answer.RefreshToken != a.refresh {
		a.refresh = answer.RefreshToken
		if a.OnRotate != nil {
			a.OnRotate(answer.RefreshToken)
		}
	}
	return a.access, nil
}

// DeviceLogin is a started device-code sign-in: the person opens
// VerificationURI and types UserCode.
type DeviceLogin struct {
	DeviceCode      string `json:"-"`
	UserCode        string `json:"userCode"`
	VerificationURI string `json:"verificationUri"`
	ExpiresIn       int    `json:"expiresIn"`
	Interval        int    `json:"interval"`
	Message         string `json:"message"`
}

// StartDeviceLogin asks Microsoft for a code the person types on another
// device.
func (a *OneDriveAuth) StartDeviceLogin(ctx context.Context) (DeviceLogin, error) {
	if err := ValidOneDriveSettings(a.Cloud, a.Tenant, a.ClientID); err != nil {
		return DeviceLogin{}, err
	}
	form := url.Values{"client_id": {a.ClientID}, "scope": {oneDriveScope}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.loginBase()+"/"+url.PathEscape(a.Tenant)+"/oauth2/v2.0/devicecode", strings.NewReader(form.Encode()))
	if err != nil {
		return DeviceLogin{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := oneDriveClient(a.Client, false).Do(request)
	if err != nil {
		return DeviceLogin{}, err
	}
	defer response.Body.Close()
	var answer struct {
		DeviceLogin
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		URI        string `json:"verification_uri"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
		oauthAnswer
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&answer); err != nil {
		return DeviceLogin{}, fmt.Errorf("Microsoft sign-in answered HTTP %d without a readable body", response.StatusCode)
	}
	if response.StatusCode != http.StatusOK || answer.DeviceCode == "" {
		if answer.Error == "unauthorized_client" || answer.Error == "invalid_client" {
			return DeviceLogin{}, fmt.Errorf("%w: the app registration does not allow this sign-in; in Azure turn on \"Allow public client flows\" and check the client ID and tenant (%v)", ErrInvalid, oauthError(answer.oauthAnswer))
		}
		return DeviceLogin{}, fmt.Errorf("%w: %v", ErrInvalid, oauthError(answer.oauthAnswer))
	}
	login := DeviceLogin{DeviceCode: answer.DeviceCode, UserCode: answer.UserCode, VerificationURI: answer.URI, ExpiresIn: answer.ExpiresIn, Interval: answer.Interval}
	if login.Interval <= 0 {
		login.Interval = 5
	}
	return login, nil
}

// Device-login states returned by PollDeviceLogin.
const (
	DevicePending  = "pending"
	DeviceDone     = "done"
	DeviceExpired  = "expired"
	DeviceDeclined = "declined"
)

// PollDeviceLogin checks once whether the person finished signing in. When
// done, the auth holds the refresh token.
func (a *OneDriveAuth) PollDeviceLogin(ctx context.Context, deviceCode string) (string, error) {
	form := url.Values{"client_id": {a.ClientID}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {deviceCode}}
	answer, status, err := postForm(ctx, oneDriveClient(a.Client, false), a.loginBase()+"/"+url.PathEscape(a.Tenant)+"/oauth2/v2.0/token", form)
	if err != nil {
		return "", err
	}
	switch {
	case status == http.StatusOK && answer.RefreshToken != "":
		a.mu.Lock()
		a.refresh, a.access = answer.RefreshToken, answer.AccessToken
		a.expiry = time.Now().Add(time.Duration(answer.ExpiresIn) * time.Second * 9 / 10)
		a.mu.Unlock()
		return DeviceDone, nil
	case status == http.StatusOK:
		return "", errors.New("Microsoft sign-in gave no refresh token; the offline_access permission is missing")
	case answer.Error == "authorization_pending" || answer.Error == "slow_down":
		return DevicePending, nil
	case answer.Error == "expired_token" || answer.Error == "code_expired":
		return DeviceExpired, nil
	case answer.Error == "authorization_declined" || answer.Error == "access_denied":
		return DeviceDeclined, nil
	}
	return "", oauthError(answer)
}

// Account names the signed-in drive, so the person sees which account it is.
func (a *OneDriveAuth) Account(ctx context.Context) (string, error) {
	var drive struct {
		DriveType string `json:"driveType"`
		Owner     struct {
			User struct {
				DisplayName string `json:"displayName"`
				Email       string `json:"email"`
			} `json:"user"`
		} `json:"owner"`
	}
	if err := (OneDrive{Auth: a}).json(ctx, http.MethodGet, a.graphBase()+"/me/drive?$select=driveType,owner", nil, &drive); err != nil {
		return "", err
	}
	name := drive.Owner.User.DisplayName
	if drive.Owner.User.Email != "" {
		name = strings.TrimSpace(name + " <" + drive.Owner.User.Email + ">")
	}
	return name, nil
}

func (t OneDrive) item(name string) (string, error) {
	if t.Auth == nil {
		return "", fmt.Errorf("%w: OneDrive is not signed in", ErrInvalid)
	}
	folder := path.Clean("/" + strings.Trim(strings.TrimSpace(t.Folder), "/"))
	if strings.Contains(t.Folder, "..") || strings.ContainsAny(t.Folder, ":\\*?\"<>|#%") {
		return "", fmt.Errorf("%w: OneDrive folder", ErrInvalid)
	}
	clean := path.Clean("/" + strings.TrimPrefix(name, "/"))
	if clean == "/" || strings.Contains(name, "..") || strings.ContainsAny(name, ":\\*?\"<>|#%") {
		return "", fmt.Errorf("%w: object name %q", ErrInvalid, name)
	}
	full := path.Join(folder, clean)
	segments := strings.Split(strings.TrimPrefix(full, "/"), "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	return t.Auth.graphBase() + "/me/drive/root:/" + strings.Join(segments, "/") + ":", nil
}

func (t OneDrive) do(ctx context.Context, method, address string, body io.Reader, header http.Header, follow bool) (*http.Response, error) {
	token, err := t.Auth.token(ctx)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	for key, values := range header {
		request.Header[key] = values
	}
	request.Header.Set("Authorization", "Bearer "+token)
	return oneDriveClient(t.Auth.Client, follow).Do(request)
}

func graphError(method string, response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	response.Body.Close()
	var failure struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &failure)
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w (%s)", ErrOneDriveSignIn, failure.Error.Code)
	case response.StatusCode == http.StatusInsufficientStorage || failure.Error.Code == "quotaLimitReached":
		return fmt.Errorf("OneDrive is full (%s)", failure.Error.Code)
	}
	return fmt.Errorf("OneDrive %s: HTTP %d %s %s", method, response.StatusCode, failure.Error.Code, failure.Error.Message)
}

func (t OneDrive) json(ctx context.Context, method, address string, input, output any) error {
	var body io.Reader
	header := http.Header{}
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		header.Set("Content-Type", "application/json")
	}
	response, err := t.do(ctx, method, address, body, header, false)
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 {
		return graphError(method, response)
	}
	defer response.Body.Close()
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(output)
}

type oneDriveWriter struct {
	store  OneDrive
	ctx    context.Context
	file   *os.File
	item   string
	err    error
	closed bool
}

func (w *oneDriveWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(data)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *oneDriveWriter) Abort(cause error) error {
	if w.err == nil {
		w.err = cause
	}
	return w.Close()
}

func (w *oneDriveWriter) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	defer func() {
		w.file.Close()
		os.Remove(w.file.Name())
	}()
	if w.err != nil {
		return w.err
	}
	size, err := w.file.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = w.file.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = w.store.upload(w.ctx, w.item, w.file, size)
	}
	w.err = err
	return err
}

func (t OneDrive) upload(ctx context.Context, item string, file *os.File, size int64) error {
	if size <= oneDriveSimpleSize {
		data, err := io.ReadAll(file)
		if err != nil {
			return err
		}
		response, err := t.do(ctx, http.MethodPut, item+"/content", bytes.NewReader(data), http.Header{"Content-Type": {"application/octet-stream"}}, false)
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
			return graphError("upload", response)
		}
		response.Body.Close()
		return nil
	}
	var session struct {
		UploadURL string `json:"uploadUrl"`
	}
	request := map[string]any{"item": map[string]any{"@microsoft.graph.conflictBehavior": "replace"}}
	if err := t.json(ctx, http.MethodPost, item+"/createUploadSession", request, &session); err != nil {
		return err
	}
	parsed, err := url.Parse(session.UploadURL)
	if err != nil || parsed.Scheme != "https" && t.Auth.GraphURL == "" {
		return fmt.Errorf("OneDrive gave an unusable upload address")
	}
	client := oneDriveClient(t.Auth.Client, false)
	cancel := func() {
		cleanup, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		if request, err := http.NewRequestWithContext(cleanup, http.MethodDelete, session.UploadURL, nil); err == nil {
			if response, err := client.Do(request); err == nil {
				response.Body.Close()
			}
		}
	}
	buffer := make([]byte, oneDriveChunk)
	for offset := int64(0); offset < size; {
		n, err := io.ReadFull(file, buffer[:min(int64(len(buffer)), size-offset)])
		if err != nil {
			cancel()
			return err
		}
		// The upload address carries its own authorization: no bearer token.
		request, err := http.NewRequestWithContext(ctx, http.MethodPut, session.UploadURL, bytes.NewReader(buffer[:n]))
		if err != nil {
			cancel()
			return err
		}
		request.ContentLength = int64(n)
		request.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+int64(n)-1, size))
		response, err := client.Do(request)
		if err != nil {
			cancel()
			return err
		}
		switch response.StatusCode {
		case http.StatusAccepted, http.StatusOK, http.StatusCreated:
			response.Body.Close()
		default:
			err := graphError("upload", response)
			cancel()
			return err
		}
		offset += int64(n)
	}
	return nil
}

func (t OneDrive) Create(ctx context.Context, name string) (io.WriteCloser, error) {
	item, err := t.item(name)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(t.SpoolDir, "onedrive-upload-*")
	if err != nil {
		return nil, fmt.Errorf("cannot stage the OneDrive upload: %w", err)
	}
	return &oneDriveWriter{store: t, ctx: ctx, file: file, item: item}, nil
}

func (t OneDrive) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	item, err := t.item(name)
	if err != nil {
		return nil, err
	}
	// Graph answers with a redirect to a pre-authorized download address;
	// the client drops the bearer token when it follows it to another host.
	response, err := t.do(ctx, http.MethodGet, item+"/content", nil, nil, true)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, graphError("download", response)
	}
	return response.Body, nil
}

func (t OneDrive) ObjectSize(ctx context.Context, name string) (int64, error) {
	item, err := t.item(name)
	if err != nil {
		return 0, err
	}
	var meta struct {
		Size   int64     `json:"size"`
		Folder *struct{} `json:"folder"`
	}
	if err := t.json(ctx, http.MethodGet, item+"?$select=size,folder", nil, &meta); err != nil {
		return 0, err
	}
	if meta.Folder != nil {
		return 0, errors.New("remote object is not a regular file")
	}
	return meta.Size, nil
}

func (t OneDrive) Remove(ctx context.Context, name string) error {
	item, err := t.item(name)
	if err != nil {
		return err
	}
	response, err := t.do(ctx, http.MethodDelete, item, nil, nil, false)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode < 300 {
		response.Body.Close()
		return nil
	}
	return graphError("delete", response)
}

func (t OneDrive) Check(ctx context.Context) error {
	return checkStore(ctx, t)
}
