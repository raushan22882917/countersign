package main

import (
	"bytes"
	"crypto/ecdh"
	"testing"

	"countersign/packages/core"
)

// The worked example in RFC 8291, appendix A.
func TestSealPush(t *testing.T) {
	b := func(s string) []byte {
		x, err := core.B64.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	own, err := ecdh.P256().NewPrivateKey(b("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	d := device{P256dh: b("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"), Auth: b("BTBZMqHH6r4Tts7J_aSIgg")}
	got, err := sealPush(d, []byte("When I grow up, I want to be a watermelon"), own, b("DGv6ra1nlYgDCS1FRnbzlw"))
	want := b("DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%v\n%x\n%x", err, got, want)
	}
}

func TestPushHost(t *testing.T) {
	for u, want := range map[string]bool{
		"https://web.push.apple.com/abc": true, "https://fcm.googleapis.com/fcm/send/x": true, "https://wns2-x.notify.windows.com/w/": true,
		"http://fcm.googleapis.com/x": false, "https://localhost/x": false, "https://169.254.169.254/": false, "https://fcm.googleapis.com.evil.com/": false,
		"https://fcm.googleapis.com:8443/": false, "https://a@fcm.googleapis.com/": false, "https://evilpush.apple.com/": false,
	} {
		if pushHost(u) != want {
			t.Error(u)
		}
	}
}
