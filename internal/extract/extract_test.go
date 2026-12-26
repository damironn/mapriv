package extract

import "testing"

func TestAnalyze(t *testing.T) {
	cases := []struct {
		name      string
		html      string
		text      string
		wantOTP   string
		wantLinks []string
	}{
		{name: "plain english", text: "Hi, your verification code is 482913. It expires in 10 minutes.", wantOTP: "482913"},
		{name: "indonesian otp with dash", text: "Kode OTP kamu: 123-456 berlaku 5 menit.", wantOTP: "123456"},
		{name: "code before keyword", text: "554433 is your login code. Do not share it.", wantOTP: "554433"},
		{name: "alphanumeric after keyword", text: "Your code: AB12CD", wantOTP: "AB12CD"},
		{name: "html code and link", html: `<p>Your code: <b>9981</b></p><a href="https://site.test/verify?t=abc">Verify now</a>`, wantOTP: "9981", wantLinks: []string{"https://site.test/verify?t=abc"}},
		{name: "text link trailing dot", text: "Klik https://site.test/reset?token=xyz untuk reset.", wantOTP: "", wantLinks: []string{"https://site.test/reset?token=xyz"}},
		{name: "no code at all", text: "Invoice #42 is ready. Total 120 USD. Year 2026.", wantOTP: ""},
		{name: "two bare numbers ambiguous", text: "Pesanan 88231 dan resi 77120 sudah dikirim", wantOTP: "88231"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Analyze(tc.html, tc.text)
			if got.OTP != tc.wantOTP {
				t.Fatalf("otp = %q, want %q (codes=%v)", got.OTP, tc.wantOTP, got.Codes)
			}
			if tc.wantLinks != nil {
				if len(got.Links) != len(tc.wantLinks) {
					t.Fatalf("links = %v, want %v", got.Links, tc.wantLinks)
				}
				for i := range tc.wantLinks {
					if got.Links[i] != tc.wantLinks[i] {
						t.Fatalf("links = %v, want %v", got.Links, tc.wantLinks)
					}
				}
			}
		})
	}
}

func TestAnalyzeHTMLEntitiesAndEmpty(t *testing.T) {
	if got := Analyze("", ""); got.OTP != "" || len(got.Codes) != 0 || len(got.Links) != 0 {
		t.Fatalf("expected empty result, got %+v", got)
	}
	html := `<div>Verification code: <span>654321</span></div>
		<a href="https://app.test/activate?a=1&amp;b=2">Activate</a>`
	got := Analyze(html, "")
	if got.OTP != "654321" {
		t.Fatalf("otp = %q, want 654321", got.OTP)
	}
	if len(got.Links) != 1 || got.Links[0] != "https://app.test/activate?a=1&b=2" {
		t.Fatalf("links = %v", got.Links)
	}
}
