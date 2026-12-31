package core

import "strconv"

// RenewMessage is what an agent's private renewal key signs to swap its token.
// It names the hash of the new token, so the token itself is not in the message.
func RenewMessage(agent, tokenHash string, ms int64) []byte {
	return []byte("countersign/v1/renew\n" + agent + "\n" + tokenHash + "\n" + strconv.FormatInt(ms, 10))
}

// Bot is what a computer says about one program that uses its key gate. The real
// key, the bot's key and what was sent through never leave the computer.
type Bot struct {
	Name    string `json:"name"`
	System  string `json:"system"`
	May     string `json:"may"`
	Calls   int    `json:"calls"`   // today
	Refused int    `json:"refused"` // today
	LastAt  string `json:"last_at"`
}
