package nodes

import "time"

// TelegramAskAgainForTest has a workspace without runs left asked about this often.
func TelegramAskAgainForTest(every time.Duration) (restore func()) {
	before := telegramAskAgain
	telegramAskAgain = every
	return func() { telegramAskAgain = before }
}
