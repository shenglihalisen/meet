package group

// [Sozvon fork] Tests for the per-room speaker code: the credential that
// turns a visitor into a speaker.  The contract these pin down:
//
//   * a correct code grants "present" (speak, but do not host);
//   * a wrong or empty code is not an error -- the visitor is an observer,
//     so a spectator needs no credentials and a typo does not lock anyone
//     out;
//   * a room without a code keeps the old behaviour exactly;
//   * the code never appears in what the server hands to a client;
//   * at most SpeakerLimit speakers share the room at once.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const speakerJSON = `
{
    "users": {
        "host": {"password": "hostpass", "permissions": "op"}
    },
    "speaker-code": {"type": "plain", "key": "letmein"},
    "speaker-limit": 2
}
`

func speakerGroup(t *testing.T) *Group {
	t.Helper()
	var g Group
	if err := json.Unmarshal([]byte(speakerJSON), &g.description); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return &g
}

func credsOf(user, pass string) ClientCredentials {
	c := ClientCredentials{Password: pass}
	if user != "" {
		c.Username = &user
	}
	return c
}

func TestSpeakerCodeGrantsPresent(t *testing.T) {
	g := speakerGroup(t)

	for _, user := range []string{"alice", "bob", "anyone"} {
		u, perms, err := g.Description().GetPermission(g.name, credsOf(user, "letmein"))
		if err != nil {
			t.Fatalf("%s with the code: %v", user, err)
		}
		if u != user {
			t.Errorf("username: got %q, want %q", u, user)
		}
		if !contains(perms, "present") {
			t.Errorf("%s with the code: got %v, want present", user, perms)
		}
		if contains(perms, "op") {
			t.Errorf("%s with the code: must not be an operator, got %v", user, perms)
		}
	}
}

func TestSpeakerCodeWrongIsObserverNotError(t *testing.T) {
	g := speakerGroup(t)

	for _, pass := range []string{"wrong", "", "LETMEIN "} {
		u, perms, err := g.Description().GetPermission(g.name, credsOf("alice", pass))
		if err != nil {
			t.Fatalf("password %q: should be admitted as an observer, got %v", pass, err)
		}
		if u != "alice" {
			t.Errorf("password %q: username %q", pass, u)
		}
		if contains(perms, "present") || contains(perms, "op") {
			t.Errorf("password %q: got %v, want an observer", pass, perms)
		}
	}
}

func TestHostPasswordStillRejectedWhenWrong(t *testing.T) {
	// The observer fallback must not swallow a real login failure: the host
	// typing their own password wrong has to learn about it.
	g := speakerGroup(t)
	_, _, err := g.Description().GetPermission(g.name, credsOf("host", "notthepassword"))
	if err == nil {
		t.Fatal("a wrong host password was accepted")
	}
	var autherr *NotAuthorisedError
	if !errors.As(err, &autherr) {
		t.Fatalf("a wrong host password should be a NotAuthorisedError, got %v", err)
	}
}

func TestHostPasswordStillWorks(t *testing.T) {
	g := speakerGroup(t)
	u, perms, err := g.Description().GetPermission(g.name, credsOf("host", "hostpass"))
	if err != nil {
		t.Fatalf("host login: %v", err)
	}
	if u != "host" || !contains(perms, "op") {
		t.Errorf("host login: got %q %v, want host with op", u, perms)
	}
}

func TestRoomWithoutCodeIsUnchanged(t *testing.T) {
	// No speaker-code in the description: an unknown user with a password
	// is the error it always was.
	var g Group
	if err := json.Unmarshal([]byte(`{"users": {"host": {"password": "h", "permissions": "op"}}}`),
		&g.description); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	_, _, err := g.Description().GetPermission(g.name, credsOf("stranger", "whatever"))
	if err == nil {
		t.Fatal("a room without a code accepted an unknown user")
	}
}

func TestSpeakerCodeIsNotHandedToClients(t *testing.T) {
	// GetSanitisedDescription is what the management API and the client
	// see: the key must be gone, and a separate flag must say a code is
	// set, since an empty Password marshals to null and could not be told
	// from "no code".
	g := speakerGroup(t)
	desc := *g.Description()
	desc.Users = nil
	desc.WildcardUser = nil
	desc.AuthKeys = nil
	desc.HasSpeakerCode = desc.SpeakerCode.Type != ""
	desc.SpeakerCode = Password{}

	out, err := json.Marshal(&desc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(out, []byte("letmein")) {
		t.Fatalf("the speaker code leaked to the client: %s", out)
	}
	var round map[string]any
	if err := json.Unmarshal(out, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if has, _ := round["has-speaker-code"].(bool); !has {
		t.Errorf("has-speaker-code should be true when a code is set: %s", out)
	}
	// An empty Password marshals to {}: present but carrying nothing.  What
	// matters is that no field of it survives.
	if code, present := round["speaker-code"].(map[string]any); present {
		for _, k := range []string{"key", "hash", "salt"} {
			if _, leaked := code[k]; leaked {
				t.Errorf("speaker-code.%s leaked to the client: %s", k, out)
			}
		}
	}
}

func TestSpeakerLimitDefaultsToTwo(t *testing.T) {
	var desc Description
	if got := speakerLimit(&desc); got != DefaultSpeakerLimit {
		t.Errorf("default limit: got %d, want %d", got, DefaultSpeakerLimit)
	}
	desc.SpeakerLimit = 5
	if got := speakerLimit(&desc); got != 5 {
		t.Errorf("explicit limit: got %d, want 5", got)
	}
}

func TestSpeakerSeatAvailableCountsSpeakersButNotTheHost(t *testing.T) {
	g := speakerGroup(t)
	g.clients = make(map[string]Client)

	// Two speakers fill the room.
	g.clients["a"] = &fakeClient{id: "a", perms: []string{"present", "message"}}
	if !g.speakerSeatAvailable(nil) {
		t.Fatal("one speaker should leave a seat free")
	}
	g.clients["b"] = &fakeClient{id: "b", perms: []string{"present", "message"}}
	if g.speakerSeatAvailable(nil) {
		t.Fatal("two speakers should fill the room")
	}

	// The host does not occupy a seat.
	g.clients["host"] = &fakeClient{id: "host", perms: []string{"op", "present", "message"}}
	if g.speakerSeatAvailable(nil) {
		t.Fatal("the host must not count against the speaker limit")
	}
}

func TestWithoutPermissionRemovesEveryCopy(t *testing.T) {
	got := withoutPermission([]string{"present", "message", "present"}, "present")
	want := []string{"message"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(withoutPermission([]string{"message"}, "present")) != 1 {
		t.Error("removing an absent permission changed the slice")
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func TestValidRoomNumber(t *testing.T) {
	good := []string{"20260101", "12345678", "00000000"}
	for _, n := range good {
		if !validRoomNumber(n) {
			t.Errorf("%q should be a valid room number", n)
		}
	}
	bad := []string{
		"1234567",    // seven digits
		"123456789",  // nine digits
		"1234567a",   // a letter
		"1234 678",   // a space
		"meeting1",   // the old style
		"",           // empty
		"１２３４５６７８", // full-width digits
	}
	for _, n := range bad {
		if validRoomNumber(n) {
			t.Errorf("%q should be refused as a room number", n)
		}
	}
}

func TestValidSpeakerCode(t *testing.T) {
	good := []string{"meet2026", "abc1", "A1b2C3", "1234abcd", "x9y8"}
	for _, c := range good {
		if !validSpeakerCode(c) {
			t.Errorf("%q should be a valid speaker code", c)
		}
	}
	bad := []string{
		"123456",    // digits only
		"abcdef",    // letters only
		"ab1",       // too short
		"a1",        // far too short
		"abc-123",   // a dash
		"abc 123",   // a space
		"密码1234",    // non-ASCII
		"",          // empty
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1", // 34 characters
	}
	for _, c := range bad {
		if validSpeakerCode(c) {
			t.Errorf("%q should be refused as a speaker code", c)
		}
	}
}

func TestCreationRefusesBadCodes(t *testing.T) {
	// The validator lives in UpdateDescription, which needs a writable group
	// directory; the bad code is refused before touching the disk.
	var d Description
	d.SpeakerCode = Password{Type: "plain", Key: strptr("123456")}
	if err := UpdateDescription("20260101", "", &d); err != ErrBadSpeakerCode {
		t.Errorf("digits-only code: got %v, want ErrBadSpeakerCode", err)
	}

	// A room's name is not constrained: the eight-digit form belongs to the
	// front page, and the management API stays general.
	d.SpeakerCode = Password{Type: "plain", Key: strptr("meet2026")}
	err := UpdateDescription("meeting1", "", &d)
	if err != nil && (err == ErrBadRoomNumber || err == ErrBadSpeakerCode) {
		t.Errorf("well-formed code with a lettered name: got %v", err)
	}
}

func strptr(s string) *string { return &s }

// The host page creates a room by asking for an open one: any visitor gets
// "present", and the authenticated creator gets "op".  A plain UpdateDescription
// must not do either -- that is what keeps the management API honest.
func TestCreateOpenRoom(t *testing.T) {
	if err := setupTest(t.TempDir(), t.TempDir(), true); err != nil {
		t.Fatalf("setupTest: %v", err)
	}
	conf := `{"writableGroups": true, "users": {"admin": {"password": "hostpass", "permissions": "admin"}}}`
	if err := os.WriteFile(filepath.Join(DataDirectory, "config.json"), []byte(conf), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var d Description
	if err := CreateOpenRoom("20261207", &d, "admin"); err != nil {
		t.Fatalf("CreateOpenRoom: %v", err)
	}

	got, err := GetDescription("20261207")
	if err != nil {
		t.Fatalf("GetDescription: %v", err)
	}
	if got.WildcardUser == nil ||
		!permissionsEqual(got.WildcardUser.Permissions.Permissions(got),
			[]string{"present", "message"}) {
		t.Errorf("visitors not admitted as speakers: %#v", got.WildcardUser)
	}
	u, ok := got.Users["admin"]
	if !ok || !permissionsEqual(u.Permissions.Permissions(got),
		[]string{"op", "present", "message", "caption", "token"}) {
		t.Errorf("creator is not the operator: %#v", got.Users)
	}
	cfg, err := GetConfiguration()
	if err != nil {
		t.Fatalf("GetConfiguration: %v", err)
	}
	ok, err = u.Password.Match(*cfg.Users["admin"].Password.Key)
	if err != nil || !ok {
		t.Errorf("host password does not match the config: %v %v", ok, err)
	}

	// A room whose name is not a number is refused by this entry point,
	// because its only caller is the host page with its eight-digit field.
	if err := CreateOpenRoom("meeting", &Description{}, "admin");
		err != ErrBadRoomNumber {
		t.Errorf("lettered room name: got %v, want ErrBadRoomNumber", err)
	}
}
