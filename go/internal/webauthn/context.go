package webauthn

import "context"

type relyingPartyKey struct{}

// WithRelyingParty stores the resolved relying party of a request, so the
// passkey handlers do not resolve it a second time.
func WithRelyingParty(ctx context.Context, rp *RelyingParty) context.Context {
	return context.WithValue(ctx, relyingPartyKey{}, rp)
}

// RelyingPartyFrom reads the relying party a middleware resolved.
func RelyingPartyFrom(ctx context.Context) (*RelyingParty, bool) {
	rp, ok := ctx.Value(relyingPartyKey{}).(*RelyingParty)

	return rp, ok && rp != nil
}
