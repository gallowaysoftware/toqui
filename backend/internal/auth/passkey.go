package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
)

// PasskeyCeremonyTTL bounds how long a Begin call's challenge can be answered.
const PasskeyCeremonyTTL = 5 * time.Minute

// Passkeys runs WebAuthn ceremonies for one relying party. Every passkey it
// creates is discoverable and user-verifying, because a passkey is the whole
// sign-in here: no email is typed first and no password follows it.
type Passkeys struct {
	wa *webauthn.WebAuthn
}

// PasskeyUser is an account as the WebAuthn library sees it. The user handle
// stored on the authenticator is the 16 bytes of ID.
type PasskeyUser struct {
	ID          uuid.UUID
	Name        string
	DisplayName string
	Credentials []webauthn.Credential
}

func (u *PasskeyUser) WebAuthnID() []byte                         { return u.ID[:] }
func (u *PasskeyUser) WebAuthnName() string                       { return u.Name }
func (u *PasskeyUser) WebAuthnDisplayName() string                { return u.DisplayName }
func (u *PasskeyUser) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

// PasskeyRelyingParty derives the relying-party id and the origins allowed to
// run ceremonies from the web app's address. A browser only offers a passkey
// to a page whose host is the id or a subdomain of it, and only in a secure
// context, so origins that cannot satisfy that are dropped.
func PasskeyRelyingParty(frontendURL string, corsOrigins []string, rpIDOverride string) (string, []string, error) {
	rpID := strings.ToLower(strings.TrimSpace(rpIDOverride))
	if rpID == "" {
		u, err := url.Parse(strings.TrimSpace(frontendURL))
		if err != nil || u.Hostname() == "" {
			return "", nil, fmt.Errorf("FRONTEND_URL %q has no host", frontendURL)
		}
		rpID = strings.ToLower(u.Hostname())
	}
	if net.ParseIP(rpID) != nil {
		return "", nil, fmt.Errorf("relying-party id %q is an IP address; passkeys need a domain name", rpID)
	}

	candidates := corsOrigins
	if len(candidates) == 0 {
		candidates = []string{frontendURL}
	}
	seen := make(map[string]bool)
	var origins []string
	for _, c := range candidates {
		u, err := url.Parse(strings.TrimSpace(c))
		if err != nil || u.Host == "" {
			continue
		}
		host := strings.ToLower(u.Hostname())
		if host != rpID && !strings.HasSuffix(host, "."+rpID) {
			continue
		}
		if u.Scheme != "https" && (u.Scheme != "http" || host != "localhost") {
			continue
		}
		origin := u.Scheme + "://" + strings.ToLower(u.Host)
		if !seen[origin] {
			seen[origin] = true
			origins = append(origins, origin)
		}
	}
	if len(origins) == 0 {
		return "", nil, fmt.Errorf("no https origin under %q among %v", rpID, candidates)
	}
	return rpID, origins, nil
}

func NewPasskeys(rpID string, origins []string) (*Passkeys, error) {
	required := true
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: "Toqui",
		RPOrigins:     origins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: &required,
			UserVerification:   protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		// No extension is requested, and password managers that stand in for
		// navigator.credentials volunteer outputs such as credProps anyway.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: PasskeyCeremonyTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: PasskeyCeremonyTTL},
		},
	})
	if err != nil {
		return nil, err
	}
	return &Passkeys{wa: wa}, nil
}

// BeginRegistration returns the creation options for the browser and the
// session to hand back to FinishRegistration. The user's existing credentials
// are excluded, so one authenticator cannot hold two passkeys for an account.
func (p *Passkeys) BeginRegistration(user *PasskeyUser) (optionsJSON string, session []byte, err error) {
	exclusions := make([]protocol.CredentialDescriptor, 0, len(user.Credentials))
	for i := range user.Credentials {
		exclusions = append(exclusions, user.Credentials[i].Descriptor())
	}
	creation, sess, err := p.wa.BeginRegistration(user, webauthn.WithExclusions(exclusions))
	if err != nil {
		return "", nil, err
	}
	return marshalCeremony(creation.Response, sess)
}

func (p *Passkeys) FinishRegistration(user *PasskeyUser, session []byte, credentialJSON string) (*webauthn.Credential, error) {
	var sess webauthn.SessionData
	if err := json.Unmarshal(session, &sess); err != nil {
		return nil, fmt.Errorf("decode session: %w", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(credentialJSON))
	if err != nil {
		return nil, err
	}
	return p.wa.CreateCredential(user, sess, parsed)
}

// BeginLogin starts a sign-in that names no account: the authenticator
// offers whichever passkeys it holds for this relying party.
func (p *Passkeys) BeginLogin() (optionsJSON string, session []byte, err error) {
	assertion, sess, err := p.wa.BeginDiscoverableLogin()
	if err != nil {
		return "", nil, err
	}
	return marshalCeremony(assertion.Response, sess)
}

// FinishLogin verifies the assertion against the account its user handle
// names, loaded through lookup. The returned credential carries the updated
// sign count and flags and must be stored.
func (p *Passkeys) FinishLogin(session []byte, credentialJSON string, lookup func(uuid.UUID) (*PasskeyUser, error)) (*PasskeyUser, *webauthn.Credential, error) {
	var sess webauthn.SessionData
	if err := json.Unmarshal(session, &sess); err != nil {
		return nil, nil, fmt.Errorf("decode session: %w", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(credentialJSON))
	if err != nil {
		return nil, nil, err
	}
	var found *PasskeyUser
	_, cred, err := p.wa.ValidatePasskeyLogin(func(_, userHandle []byte) (webauthn.User, error) {
		id, err := uuid.FromBytes(userHandle)
		if err != nil {
			return nil, errors.New("user handle is not an account id")
		}
		found, err = lookup(id)
		if err != nil {
			return nil, err
		}
		return found, nil
	}, sess, parsed)
	if err != nil {
		return nil, nil, err
	}
	return found, cred, nil
}

// SessionUserID reads the account id a registration session was begun for.
func SessionUserID(session []byte) (uuid.UUID, error) {
	var sess webauthn.SessionData
	if err := json.Unmarshal(session, &sess); err != nil {
		return uuid.Nil, fmt.Errorf("decode session: %w", err)
	}
	return uuid.FromBytes(sess.UserID)
}

func marshalCeremony(options any, sess *webauthn.SessionData) (string, []byte, error) {
	opts, err := json.Marshal(options)
	if err != nil {
		return "", nil, fmt.Errorf("encode options: %w", err)
	}
	session, err := json.Marshal(sess)
	if err != nil {
		return "", nil, fmt.Errorf("encode session: %w", err)
	}
	return string(opts), session, nil
}

// PasskeyErrorDetail is the library's internal explanation of a failed
// ceremony, for logs. Its Error() string alone says only "bad request".
func PasskeyErrorDetail(err error) string {
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.DevInfo != "" {
		return perr.Details + ": " + perr.DevInfo
	}
	return err.Error()
}
