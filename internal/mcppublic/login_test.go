package mcppublic

import (
	"strconv"
	"testing"
	"time"
)

func TestLoginGuessesReserveBeforeHashingAndIgnoreSourcePort(t *testing.T) {
	var guesses loginGuesses
	now := time.Now()
	var reserved []func(bool)
	for i := 0; i < guessLimit; i++ {
		finish := guesses.reserve("127.0.0.1:1234", "wife", now)
		if finish == nil {
			t.Fatalf("attempt %d refused before the limit", i+1)
		}
		reserved = append(reserved, finish)
	}
	if guesses.reserve("127.0.0.1:5678", "wife", now) != nil {
		t.Fatal("a different source port bypassed the pending reservations")
	}
	reserved[0](true)
	finish := guesses.reserve("127.0.0.1:5678", "wife", now)
	if finish == nil {
		t.Fatal("a successful login used up a guess")
	}
	finish(false)
	for _, finish := range reserved[1:] {
		finish(false)
	}
	if guesses.reserve("127.0.0.1:1234", "wife", now.Add(guessWindow-time.Second)) != nil {
		t.Fatal("the block ended before the window expired")
	}
	if finish := guesses.reserve("127.0.0.1:1234", "wife", now.Add(guessWindow)); finish == nil {
		t.Fatal("the block survived the end of the window")
	} else {
		finish(true)
	}
}

func TestLoginGuessesTreatUnknownLoginsSeparatelyAndStayBounded(t *testing.T) {
	var guesses loginGuesses
	now := time.Now()
	for range guessLimit {
		guesses.reserve("127.0.0.1:1", "nobody", now)
	}
	if guesses.reserve("127.0.0.1:1", "nobody", now) != nil {
		t.Fatal("an unknown login was not limited")
	}
	if guesses.reserve("127.0.0.1:1", "somebody", now) == nil {
		t.Fatal("one unknown login blocked another")
	}
	for i := range maxGuessBuckets * 2 {
		guesses.reserve("127.0.0.1:1", strconv.Itoa(i), now)
	}
	if len(guesses.buckets) > maxGuessBuckets {
		t.Fatalf("kept %d buckets", len(guesses.buckets))
	}
}

func TestExtraRedirectsKeepChatGPT(t *testing.T) {
	const other = "http://127.0.0.1:9000/callback"
	cfg := Config{redirects: []string{other}}
	if cfg.redirect(chatGPTCallback) == nil || cfg.redirect(other) == nil {
		t.Fatal("a configured callback was refused")
	}
	if cfg.redirect("https://evil.example/callback") != nil || (Config{}).redirect(other) != nil {
		t.Fatal("an unlisted callback was accepted")
	}
}
