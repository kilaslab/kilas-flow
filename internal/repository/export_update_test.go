package repository

// SetCredentialUpdateHook installs a function an update calls between reading
// a credential and writing it back, so a test can have another writer get in.
func SetCredentialUpdateHook(store CredentialRepository, hook func()) {
	store.(*GORMCredentialStore).updateHook = hook
}

// ErrOtherCredential is errOtherCredential.
var ErrOtherCredential = errOtherCredential
