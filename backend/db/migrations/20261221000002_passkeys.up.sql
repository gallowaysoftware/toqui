CREATE TABLE webauthn_credentials (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id BYTEA NOT NULL UNIQUE,
    -- The go-webauthn credential record (public key, flags, sign count), as that library serialises it.
    credential JSONB NOT NULL,
    name VARCHAR(100) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at TIMESTAMPTZ
);

CREATE INDEX idx_webauthn_credentials_user ON webauthn_credentials(user_id);

-- One row per ceremony in flight. A row is deleted by the finish call that reads it, so a challenge answers once.
CREATE TABLE webauthn_challenges (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    purpose VARCHAR(16) NOT NULL CHECK (purpose IN ('login', 'register', 'signup')),
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    session JSONB NOT NULL,
    -- signup only: the account to create once the passkey verifies.
    pending_email VARCHAR(256),
    pending_name VARCHAR(256),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX idx_webauthn_challenges_expires ON webauthn_challenges(expires_at);
