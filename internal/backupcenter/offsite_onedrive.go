package backupcenter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

// A OneDrive target is signed in with the device-code flow: the panel asks
// Microsoft for a short code, the person enters it at microsoft.com/devicelogin
// on any device and approves, and the panel keeps the refresh token (sealed
// like every other target secret). The tokens never reach the browser.

type driveLogin struct {
	actor    string
	auth     *objstore.OneDriveAuth
	device   string
	expires  time.Time
	interval time.Duration
	polled   time.Time
	state    string
	account  string
}

// OneDriveLoginStart is what the person needs to sign in.
type OneDriveLoginStart struct {
	ID              string `json:"id"`
	UserCode        string `json:"userCode"`
	VerificationURI string `json:"verificationUri"`
	ExpiresIn       int    `json:"expiresIn"`
	Interval        int    `json:"interval"`
}

// OneDriveLoginState is "pending", "done" (Account set), "expired" or
// "declined".
type OneDriveLoginState struct {
	State   string `json:"state"`
	Account string `json:"account,omitempty"`
}

// newDriveAuth builds a sign-in; tests point it at a fake Microsoft.
var newDriveAuth = objstore.NewOneDriveAuth

func oneDriveDefaults(cloud, tenant string) (string, string) {
	cloud = strings.ToLower(strings.TrimSpace(cloud))
	if cloud == "" {
		cloud = objstore.OneDriveGlobal
	}
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		tenant = "consumers"
	}
	return cloud, tenant
}

// StartOneDriveLogin asks Microsoft for a sign-in code.
func (o *Offsite) StartOneDriveLogin(ctx context.Context, actor hosts.User, cloud, tenant, clientID string) (OneDriveLoginStart, error) {
	if err := o.ready(); err != nil {
		return OneDriveLoginStart{}, err
	}
	if err := requireAdmin(actor); err != nil {
		return OneDriveLoginStart{}, err
	}
	cloud, tenant = oneDriveDefaults(cloud, tenant)
	clientID = strings.TrimSpace(clientID)
	if err := objstore.ValidOneDriveSettings(cloud, tenant, clientID); err != nil {
		return OneDriveLoginStart{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	auth := newDriveAuth(cloud, tenant, clientID, "")
	started, err := auth.StartDeviceLogin(ctx)
	if err != nil {
		return OneDriveLoginStart{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	id := "odl-" + uuid.NewString()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.driveLogins == nil {
		o.driveLogins = map[string]*driveLogin{}
	}
	now := o.now()
	for key, login := range o.driveLogins {
		if now.After(login.expires.Add(10 * time.Minute)) {
			delete(o.driveLogins, key)
		}
	}
	if len(o.driveLogins) >= 32 {
		return OneDriveLoginStart{}, fmt.Errorf("%w: too many sign-ins in progress; try again in a few minutes", ErrInvalid)
	}
	expires := started.ExpiresIn
	if expires <= 0 || expires > 3600 {
		expires = 900
	}
	o.driveLogins[id] = &driveLogin{actor: actor.ID, auth: auth, device: started.DeviceCode, expires: now.Add(time.Duration(expires) * time.Second), interval: time.Duration(started.Interval) * time.Second, state: objstore.DevicePending}
	return OneDriveLoginStart{ID: id, UserCode: started.UserCode, VerificationURI: started.VerificationURI, ExpiresIn: expires, Interval: started.Interval}, nil
}

// PollOneDriveLogin checks whether the person has approved the sign-in.
func (o *Offsite) PollOneDriveLogin(ctx context.Context, actor hosts.User, id string) (OneDriveLoginState, error) {
	if err := requireAdmin(actor); err != nil {
		return OneDriveLoginState{}, err
	}
	o.mu.Lock()
	login := o.driveLogins[id]
	o.mu.Unlock()
	if login == nil || login.actor != actor.ID {
		return OneDriveLoginState{}, ErrNotFound
	}
	now := o.now()
	o.mu.Lock()
	state, account, early := login.state, login.account, now.Sub(login.polled) < login.interval
	if state == objstore.DevicePending && now.After(login.expires) {
		login.state, state = objstore.DeviceExpired, objstore.DeviceExpired
	}
	if state != objstore.DevicePending || early {
		o.mu.Unlock()
		return OneDriveLoginState{State: state, Account: account}, nil
	}
	login.polled = now
	o.mu.Unlock()
	next, err := login.auth.PollDeviceLogin(ctx, login.device)
	if err != nil {
		return OneDriveLoginState{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if next == objstore.DeviceDone {
		if account, err = login.auth.Account(ctx); err != nil {
			return OneDriveLoginState{}, fmt.Errorf("%w: signed in, but the drive cannot be read: %v", ErrInvalid, err)
		}
	}
	o.mu.Lock()
	login.state, login.account = next, account
	o.mu.Unlock()
	return OneDriveLoginState{State: next, Account: account}, nil
}

// takeDriveLogin hands over a finished sign-in once.
func (o *Offsite) takeDriveLogin(actor hosts.User, id string) (*driveLogin, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	login := o.driveLogins[id]
	if login == nil || login.actor != actor.ID || login.state != objstore.DeviceDone {
		return nil, fmt.Errorf("%w: the OneDrive sign-in is not finished or has expired; sign in again", ErrInvalid)
	}
	delete(o.driveLogins, id)
	return login, nil
}

// prepareOneDrive checks a OneDrive target and takes a finished sign-in into
// its secret. A changed account, tenant or app needs a new sign-in.
func (o *Offsite) prepareOneDrive(ctx context.Context, actor hosts.User, target *OffsiteTarget, secret *offsiteSecret, authorization string, existing *OffsiteTarget) error {
	_ = ctx
	target.Cloud, target.Tenant = oneDriveDefaults(target.Cloud, target.Tenant)
	target.ClientID = strings.TrimSpace(target.ClientID)
	if err := objstore.ValidOneDriveSettings(target.Cloud, target.Tenant, target.ClientID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	target.Path = strings.TrimSpace(target.Path)
	if target.Path == "" {
		target.Path = "/Apps/ServerPanel"
	}
	if strings.Contains(target.Path, "..") || strings.ContainsAny(target.Path, ":\\*?\"<>|#%") {
		return fmt.Errorf("%w: the OneDrive folder cannot contain .. or : \\ * ? \" < > | # %%", ErrInvalid)
	}
	target.Endpoint, target.Host, target.Username, target.AccessKey = "", "", "", ""
	if authorization != "" {
		login, err := o.takeDriveLogin(actor, authorization)
		if err != nil {
			return err
		}
		if login.auth.Cloud != target.Cloud || login.auth.Tenant != target.Tenant || !strings.EqualFold(login.auth.ClientID, target.ClientID) {
			return fmt.Errorf("%w: the sign-in was made with other settings; sign in again", ErrInvalid)
		}
		secret.RefreshToken, target.Account = login.auth.RefreshToken(), login.account
		return nil
	}
	if existing == nil || secret.RefreshToken == "" {
		return fmt.Errorf("%w: sign in to OneDrive first", ErrInvalid)
	}
	if existing.Cloud != target.Cloud || existing.Tenant != target.Tenant || !strings.EqualFold(existing.ClientID, target.ClientID) {
		return fmt.Errorf("%w: the cloud, tenant or app changed; sign in to OneDrive again", ErrInvalid)
	}
	target.Account = existing.Account
	return nil
}

// driveAuth returns the sign-in of a target. The cached one is shared by all
// copies of a saved target and stores a rotated refresh token, unless the
// target was signed in again meanwhile.
func (o *Offsite) driveAuth(target OffsiteTarget, secret offsiteSecret, cached bool) *objstore.OneDriveAuth {
	if !cached || target.ID == "" {
		return newDriveAuth(target.Cloud, target.Tenant, target.ClientID, secret.RefreshToken)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.drives == nil {
		o.drives = map[string]*objstore.OneDriveAuth{}
	}
	if auth := o.drives[target.ID]; auth != nil {
		return auth
	}
	auth := newDriveAuth(target.Cloud, target.Tenant, target.ClientID, secret.RefreshToken)
	stored := secret.RefreshToken
	auth.OnRotate = func(next string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		saved, sealed, err := o.Store.GetTarget(ctx, target.ID)
		if err != nil {
			return
		}
		current, err := o.secret(sealed)
		if err != nil || current.RefreshToken != stored {
			return
		}
		current.RefreshToken = next
		resealed, err := o.seal(current)
		if err != nil {
			return
		}
		if o.Store.SaveTarget(ctx, saved, resealed) == nil {
			stored = next
		}
	}
	o.drives[target.ID] = auth
	return auth
}

func (o *Offsite) forgetDrive(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.drives, id)
}
