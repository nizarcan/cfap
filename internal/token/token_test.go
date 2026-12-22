package token

import (
	"errors"
	"testing"
)

func TestMemoryStore(t *testing.T) {
	s := NewMemory()
	if _, err := s.Get("work"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing = %v; want ErrNotFound", err)
	}
	want := Credentials{ClientID: "id", ClientSecret: "secret"}
	if err := s.Set("work", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("work")
	if err != nil || got != want {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if err := s.Delete("work"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("work"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete missing = %v; want ErrNotFound", err)
	}
}

func TestValidName(t *testing.T) {
	for _, name := range []string{"a", "work", "work-1", "a_b.c", "A1"} {
		if !ValidName(name) {
			t.Errorf("ValidName(%q) = false", name)
		}
	}
	for _, name := range []string{"", "-work", ".work", "bad/name", "bad name", "bad:name"} {
		if ValidName(name) {
			t.Errorf("ValidName(%q) = true", name)
		}
	}
}

func TestSecurityAddCommand(t *testing.T) {
	cmd, err := securityAddCommand("cf-access-work", "client-id", "s3cr3t")
	if err != nil {
		t.Fatal(err)
	}
	want := "add-generic-password -U -a \"client-id\" -s \"cf-access-work\" -X \"733363723374\"\n"
	if cmd != want {
		t.Errorf("command = %q; want %q", cmd, want)
	}
	if _, err := securityAddCommand("bad service", "client-id", "x"); err == nil {
		t.Error("unsafe service accepted")
	}
	if _, err := securityAddCommand("cf-access-work", "bad\"account", "x"); err == nil {
		t.Error("unsafe account accepted")
	}
}
