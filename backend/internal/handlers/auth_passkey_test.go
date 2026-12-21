package handlers

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
)

func TestPasskeyName(t *testing.T) {
	tests := map[string]string{
		"":                    defaultPasskeyName,
		"   \t\n":             defaultPasskeyName,
		"  Laptop  ":          "Laptop",
		"Mac\x00Book\x1b[31m": "MacBook[31m",
		"Téléphone de Zoé":    "Téléphone de Zoé",
	}
	for in, want := range tests {
		if got := passkeyName(in); got != want {
			t.Errorf("passkeyName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPasskeyRPCs_UnimplementedWhenDisabled(t *testing.T) {
	h := &AuthHandler{}
	ctx := context.Background()

	_, loginErr := h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
	_, finishErr := h.FinishPasskeyLogin(ctx, connect.NewRequest(&toquiv1.FinishPasskeyLoginRequest{}))
	_, signupErr := h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{}))
	_, signupFinishErr := h.FinishPasskeySignup(ctx, connect.NewRequest(&toquiv1.FinishPasskeySignupRequest{}))
	_, addErr := h.BeginPasskeyRegistration(ctx, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{}))
	_, addFinishErr := h.FinishPasskeyRegistration(ctx, connect.NewRequest(&toquiv1.FinishPasskeyRegistrationRequest{}))
	for name, err := range map[string]error{
		"BeginPasskeyLogin": loginErr, "FinishPasskeyLogin": finishErr,
		"BeginPasskeySignup": signupErr, "FinishPasskeySignup": signupFinishErr,
		"BeginPasskeyRegistration": addErr, "FinishPasskeyRegistration": addFinishErr,
	} {
		if connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: got %v, want Unimplemented", name, err)
		}
	}

	providers, err := h.GetAuthProviders(ctx, connect.NewRequest(&toquiv1.GetAuthProvidersRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if providers.Msg.Passkeys {
		t.Error("GetAuthProviders reports passkeys without a relying party")
	}
}
