package iam

import (
	"context"
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

type inviteeReader struct {
	RequestReader
	emails []string
	id     int64
	err    error
}

func (r *inviteeReader) AccountIDByEmail(_ context.Context, email string) (int64, error) {
	r.emails = append(r.emails, email)
	return r.id, r.err
}

func TestResolveInviteeAcceptsDecimalIDOrNormalizedBareEmail(t *testing.T) {
	for _, test := range []struct {
		input string
		id    int64
		email string
	}{
		{"43", 43, ""},
		{" 43\n", 43, ""},
		{"9007199254740993", 9007199254740993, ""},
		{"9223372036854775807", 9223372036854775807, ""},
		{"Member@Example.Invalid", 43, "member@example.invalid"},
		{"  Member@Example.Invalid\n", 43, "member@example.invalid"},
	} {
		t.Run(test.input, func(t *testing.T) {
			reader := &inviteeReader{id: 43}
			service, err := NewRequestService(reader)
			if err != nil {
				t.Fatal(err)
			}
			id, err := service.ResolveInvitee(context.Background(), test.input)
			if err != nil || id != test.id {
				t.Fatal("invitee identity changed", id, err)
			}
			if test.email == "" {
				if len(reader.emails) != 0 {
					t.Fatal("numeric ID unexpectedly read accounts", reader.emails)
				}
			} else if len(reader.emails) != 1 || reader.emails[0] != test.email {
				t.Fatal("email normalization or single lookup changed", reader.emails)
			}
		})
	}
}

func TestResolveInviteeRejectsMalformedAccountBeforeLookup(t *testing.T) {
	for _, input := range []string{"", " ", "0", "-1", "+43", "043", "9223372036854775808", "43.0", "４３",
		"member", "Name <member@example.invalid>", "<member@example.invalid>", "member@example.invalid (Name)",
		"one@example.invalid,two@example.invalid", "member@", strings.Repeat("a", 245) + "@example.invalid"} {
		t.Run(input, func(t *testing.T) {
			reader := &inviteeReader{id: 43}
			service, err := NewRequestService(reader)
			if err != nil {
				t.Fatal(err)
			}
			id, err := service.ResolveInvitee(context.Background(), input)
			var failure *biz.Error
			if id != 0 || !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || len(reader.emails) != 0 {
				t.Fatal("malformed account reached lookup or was accepted", id, err, reader.emails)
			}
		})
	}
}

func TestResolveInviteePreservesUnknownAccountAndStorageErrors(t *testing.T) {
	for _, expected := range []error{&biz.Error{Code: biz.CodeNotFound, Message: "Account not found"}, context.Canceled, errors.New("storage unavailable")} {
		reader := &inviteeReader{err: expected}
		service, err := NewRequestService(reader)
		if err != nil {
			t.Fatal(err)
		}
		id, err := service.ResolveInvitee(context.Background(), "member@example.invalid")
		if id != 0 || !errors.Is(err, expected) || len(reader.emails) != 1 {
			t.Fatal("lookup error swallowed or retried", id, err, reader.emails)
		}
	}
}
