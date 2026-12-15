package repository

import "time"

// SetRenewalLeaseTiming shortens a refreshing store's lease and its poll, so a
// test can watch a dead holder's lease expire without waiting minutes.
func SetRenewalLeaseTiming(store CredentialRepository, ttl, poll time.Duration) {
	refreshing := store.(*RefreshingCredentialStore)
	refreshing.leaseTTL = ttl
	refreshing.leasePoll = poll
}

// RenewalLeaseKey is the lease key a refresh of one refresh token claims, so a
// test can hold it as a holder that died would.
func RenewalLeaseKey(credentialID, refreshToken string) string {
	return oAuth2RenewalKey(credentialID, refreshToken)
}

// SetRenewalClaimHook installs a function a refreshing store calls between
// reading a credential and claiming the lease on its refresh token, so a test
// can have another replica finish a whole refresh in that gap.
func SetRenewalClaimHook(store CredentialRepository, hook func()) {
	store.(*RefreshingCredentialStore).claimHook = hook
}
