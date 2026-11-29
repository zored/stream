package main

import "testing"

func TestVkwsHistoryImagesAndPreview(t *testing.T) {
	b := []byte(`{"status":{"code":20000},"results":{"yours":{"lastRead":1},"messages":[{"msgId":2,"text":"see","filesharing":[{"id":"f1","mime":"image/png"},{"id":"f2","mime":"application/pdf"}]}]}}`)
	d, err := parseVkwsHistory("a@x", b)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.msgs) != 1 || len(d.msgs[0].images) != 1 || d.msgs[0].images[0] != "f1" {
		t.Fatalf("%+v", d.msgs)
	}
	u, err := parseVkwsPreview([]byte(`{"status":{"code":20000},"result":{"previews":{"192":"s","800":"m"}}}`))
	if err != nil || u != "m" {
		t.Fatalf("%q %v", u, err)
	}
	if _, err := parseVkwsPreview([]byte(`{"status":{"code":20000},"result":{"previews":{}}}`)); err == nil {
		t.Fatal("no preview must fail")
	}
}
