// Package personal holds one Go type per personal-data domain in the database.
// Printing, formatting or logging a value of these types shows a mask. The raw value needs Reveal().
package personal

import "log/slog"

const mask = "***"

type Name string
type Email string
type Phone string
type Address string
type FreeText string
type NationalIDEncrypted []byte

// One ciphertext type per kind, so that e-mail ciphertext cannot be passed where phone ciphertext goes.
type EmailEncrypted []byte
type PhoneEncrypted []byte
type AddressEncrypted []byte
type JSON string
type ActorRef int64

func (Name) String() string                { return mask }
func (Email) String() string               { return mask }
func (Phone) String() string               { return mask }
func (Address) String() string             { return mask }
func (FreeText) String() string            { return mask }
func (NationalIDEncrypted) String() string { return mask }
func (EmailEncrypted) String() string      { return mask }
func (PhoneEncrypted) String() string      { return mask }
func (AddressEncrypted) String() string    { return mask }
func (JSON) String() string                { return mask }
func (ActorRef) String() string            { return mask }

func (Name) LogValue() slog.Value                { return slog.StringValue(mask) }
func (Email) LogValue() slog.Value               { return slog.StringValue(mask) }
func (Phone) LogValue() slog.Value               { return slog.StringValue(mask) }
func (Address) LogValue() slog.Value             { return slog.StringValue(mask) }
func (FreeText) LogValue() slog.Value            { return slog.StringValue(mask) }
func (NationalIDEncrypted) LogValue() slog.Value { return slog.StringValue(mask) }
func (EmailEncrypted) LogValue() slog.Value      { return slog.StringValue(mask) }
func (PhoneEncrypted) LogValue() slog.Value      { return slog.StringValue(mask) }
func (AddressEncrypted) LogValue() slog.Value    { return slog.StringValue(mask) }
func (JSON) LogValue() slog.Value                { return slog.StringValue(mask) }
func (ActorRef) LogValue() slog.Value            { return slog.StringValue(mask) }

func (v Name) Reveal() string     { return string(v) }
func (v Email) Reveal() string    { return string(v) }
func (v Phone) Reveal() string    { return string(v) }
func (v Address) Reveal() string  { return string(v) }
func (v FreeText) Reveal() string { return string(v) }
func (v ActorRef) Reveal() int64  { return int64(v) }
