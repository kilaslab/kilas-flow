package nodes

import "time"

// TelegramAskAgainForTest has a workspace without runs left asked about this often.
func TelegramAskAgainForTest(every time.Duration) (restore func()) {
	before := telegramAskAgain
	telegramAskAgain = every
	return func() { telegramAskAgain = before }
}

// PaceForTest has the pollers look at their triggers this often, and lease them
// for so long.
func (pollers *TelegramPollers) PaceForTest(interval, lease time.Duration) *TelegramPollers {
	pollers.interval, pollers.lease = interval, lease
	return pollers
}

// AloneForTest has a trigger that shared its bot count as working again this soon.
func (pollers *TelegramPollers) AloneForTest(alone time.Duration) *TelegramPollers {
	pollers.alone = alone
	return pollers
}

// OwnerForTest names the leases of the pollers.
func (pollers *TelegramPollers) OwnerForTest() string { return pollers.owner }
