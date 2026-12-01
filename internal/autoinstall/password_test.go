package autoinstall

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openwall/yescrypt-go"
)

func TestCompilePasswordUsesRandomYescryptSalt(t *testing.T) {
	form := validForm()
	first, _, err := Compile(form)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Compile(form)
	if err != nil {
		t.Fatal(err)
	}
	if first.PasswordHash == second.PasswordHash {
		t.Fatal("password salts reused")
	}
	for _, hash := range []string{first.PasswordHash, second.PasswordHash} {
		if !strings.HasPrefix(hash, "$y$j9T$") {
			t.Fatal("wrong password format")
		}
		verified, err := yescrypt.Hash([]byte(form.Password), []byte(hash))
		if err != nil || !bytes.Equal(verified, []byte(hash)) {
			t.Fatal("password hash does not verify")
		}
		wrong, err := yescrypt.Hash([]byte("wrong-password"), []byte(hash))
		if err != nil || bytes.Equal(wrong, []byte(hash)) {
			t.Fatal("incorrect password verified")
		}
	}
}

func TestHashYescryptRespectsContextCancellationWhenFull(t *testing.T) {
	// Occupy all semaphore slots.
	for i := 0; i < cap(yescryptSem); i++ {
		yescryptSem <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(yescryptSem); i++ {
			<-yescryptSem
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := HashYescrypt(ctx, []byte("secret"), []byte("$y$j9T$abcdefghijklmnopqrstuv"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HashYescrypt when semaphore full = %v, want context.DeadlineExceeded", err)
	}
}
