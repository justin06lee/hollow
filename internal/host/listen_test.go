package host

import (
	"reflect"
	"testing"
)

func TestAHostKeptToLoopbackAdvertisesOnlyLoopback(t *testing.T) {
	got := URLs(7193, []string{"127.0.0.1:7193"})
	if want := []string{"http://127.0.0.1:7193"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("URLs = %v, want %v", got, want)
	}
}

func TestFixedAddressesComeBeforeLoopback(t *testing.T) {
	got := URLs(7070, []string{"127.0.0.1:7070", "10.9.8.7:7070"})
	if want := []string{"http://10.9.8.7:7070", "http://127.0.0.1:7070"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("URLs = %v, want %v", got, want)
	}
}

func TestLeftToItselfAHostEndsWithLoopback(t *testing.T) {
	got := URLs(7070, nil)
	if len(got) == 0 || got[len(got)-1] != "http://127.0.0.1:7070" {
		t.Fatalf("URLs = %v", got)
	}
}
