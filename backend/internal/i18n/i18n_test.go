package i18n

import (
	"net/http/httptest"
	"testing"
)

func TestTranslate(t *testing.T) {
	c := build(map[string]string{
		"Neplatný svazek.":                  "Invalid volume.",
		"Limit rychlosti je 0 až %d KiB/s.": "The speed limit is 0 to %d KiB/s.",
		"%s: klient %s je uvedený dvakrát.": "%s: client %s is listed twice.",
		"Smazána sdílená složka %s%s":       "Deleted shared folder %s%s",
		" (včetně dat)":                     " (including data)",
		"Použito nastavení (%s)":            "Settings applied (%s)",
		"zapnuto":                           "on",
		"Využito %d %%":                     "%d %% used",
		"Zbývá 5 %%.":                       "5 %% left.",
		"Uživatel %s, skupina %s":           "Group %[2]s, user %[1]s",
	})
	for in, want := range map[string]string{
		"Neplatný svazek.":                          "Invalid volume.",
		"Limit rychlosti je 0 až 8000 KiB/s.":       "The speed limit is 0 to 8000 KiB/s.",
		"data: klient 10.0.0.1 je uvedený dvakrát.": "data: client 10.0.0.1 is listed twice.",
		"Smazána sdílená složka foto (včetně dat)":  "Deleted shared folder foto (including data)",
		"Smazána sdílená složka foto":               "Deleted shared folder foto",
		"Použito nastavení (zapnuto)":               "Settings applied (on)",
		"Využito 40 %":                              "40 % used",
		"Zbývá 5 %.":                                "5 % left.",
		"Uživatel jan, skupina lidé":                "Group lidé, user jan",
		"Neznámý text zůstane.":                     "Neznámý text zůstane.",
		"Šárka":                                     "Šárka",
	} {
		if got := c.translate(in, 0); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestFromRequest(t *testing.T) {
	for al, want := range map[string]string{"en": EN, "en-GB,cs;q=0.8": EN, "cs": "", "cs-CZ,en;q=0.9": "", "": ""} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Language", al)
		if got := FromRequest(r); got != want {
			t.Errorf("%q: got %q", al, got)
		}
	}
}

func TestJSONKeepsNumbersAndKeys(t *testing.T) {
	in := []byte(`{"čas":1234567890123456789,"x":[1.5,"Šárka"],"ok":true}` + "\n")
	if got := string(JSON(EN, in)); got != string(in) {
		t.Errorf("unchanged document re-encoded: %s", got)
	}
	once.Do(load)
	saved := cat
	defer func() { cat = saved }()
	cat = build(map[string]string{"Neplatný svazek.": "Invalid volume."})
	got := string(JSON(EN, []byte(`{"n":1234567890123456789,"e":{"message":"Neplatný svazek."}}`)))
	if want := `{"e":{"message":"Invalid volume."},"n":1234567890123456789}` + "\n"; got != want {
		t.Errorf("got %s", got)
	}
}
