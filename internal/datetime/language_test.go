package datetime_test

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
)

// What Luxon 3 gives for each token on Node.js 22 with setLocale('id').
func TestTokensInIndonesianAreThoseOfLuxon(t *testing.T) {
	t.Parallel()
	tokens := strings.Split("yyyy|MMM|MMMM|MMMMM|LLL|LLLL|ccc|cccc|ccccc|EEE|EEEE|EEEEE|G|GG|GGGGG|a|ZZZZ|D|DD|DDD|DDDD|t|tt|ttt|T|TT|TTT|f|ff|fff|F|FF|FFF", "|")
	for _, test := range []struct{ at, zone, want string }{
		{"2026-08-03T13:05:09", "Asia/Jakarta", `2026|Agu|Agustus|A|Agu|Agustus|Sen|Senin|S|Sen|Senin|S|M|Masehi|M|PM|WIB|3/8/2026|3 Agu 2026|3 Agustus 2026|Senin, 3 Agustus 2026|13.05|13.05.09|13.05.09 WIB|13.05|13.05.09|13.05.09 WIB|3/8/2026, 13.05|3 Agu 2026, 13.05|3 Agustus 2026 pukul 13.05 WIB|3/8/2026, 13.05.09|3 Agu 2026, 13.05.09|3 Agustus 2026 pukul 13.05.09 WIB`},
		{"2026-02-01T00:05:09", "Asia/Jakarta", `2026|Feb|Februari|F|Feb|Februari|Min|Minggu|M|Min|Minggu|M|M|Masehi|M|AM|WIB|1/2/2026|1 Feb 2026|1 Februari 2026|Minggu, 1 Februari 2026|00.05|00.05.09|0.05.09 WIB|00.05|00.05.09|0.05.09 WIB|1/2/2026, 00.05|1 Feb 2026, 00.05|1 Februari 2026 pukul 00.05 WIB|1/2/2026, 00.05.09|1 Feb 2026, 00.05.09|1 Februari 2026 pukul 0.05.09 WIB`},
		{"2026-05-08T07:45:00", "Asia/Makassar", `2026|Mei|Mei|M|Mei|Mei|Jum|Jumat|J|Jum|Jumat|J|M|Masehi|M|AM|WITA|8/5/2026|8 Mei 2026|8 Mei 2026|Jumat, 8 Mei 2026|07.45|07.45.00|7.45.00 WITA|07.45|07.45.00|7.45.00 WITA|8/5/2026, 07.45|8 Mei 2026, 07.45|8 Mei 2026 pukul 07.45 WITA|8/5/2026, 07.45.00|8 Mei 2026, 07.45.00|8 Mei 2026 pukul 7.45.00 WITA`},
		{"2026-10-22T21:00:00", "Asia/Jayapura", `2026|Okt|Oktober|O|Okt|Oktober|Kam|Kamis|K|Kam|Kamis|K|M|Masehi|M|PM|WIT|22/10/2026|22 Okt 2026|22 Oktober 2026|Kamis, 22 Oktober 2026|21.00|21.00.00|21.00.00 WIT|21.00|21.00.00|21.00.00 WIT|22/10/2026, 21.00|22 Okt 2026, 21.00|22 Oktober 2026 pukul 21.00 WIT|22/10/2026, 21.00.00|22 Okt 2026, 21.00.00|22 Oktober 2026 pukul 21.00.00 WIT`},
		{"2026-12-25T09:30:00", "America/New_York", `2026|Des|Desember|D|Des|Desember|Jum|Jumat|J|Jum|Jumat|J|M|Masehi|M|AM|EST|25/12/2026|25 Des 2026|25 Desember 2026|Jumat, 25 Desember 2026|09.30|09.30.00|9.30.00 EST|09.30|09.30.00|9.30.00 EST|25/12/2026, 09.30|25 Des 2026, 09.30|25 Desember 2026 pukul 09.30 EST|25/12/2026, 09.30.00|25 Des 2026, 09.30.00|25 Desember 2026 pukul 9.30.00 EST`},
		{"2026-03-14T18:00:00", "Asia/Kolkata", `2026|Mar|Maret|M|Mar|Maret|Sab|Sabtu|S|Sab|Sabtu|S|M|Masehi|M|PM|GMT+5.30|14/3/2026|14 Mar 2026|14 Maret 2026|Sabtu, 14 Maret 2026|18.00|18.00.00|18.00.00 GMT+5.30|18.00|18.00.00|18.00.00 GMT+5.30|14/3/2026, 18.00|14 Mar 2026, 18.00|14 Maret 2026 pukul 18.00 GMT+5.30|14/3/2026, 18.00.00|14 Mar 2026, 18.00.00|14 Maret 2026 pukul 18.00.00 GMT+5.30`},
		{"2026-07-01T12:00:00", "UTC", `2026|Jul|Juli|J|Jul|Juli|Rab|Rabu|R|Rab|Rabu|R|M|Masehi|M|PM|UTC|1/7/2026|1 Jul 2026|1 Juli 2026|Rabu, 1 Juli 2026|12.00|12.00.00|12.00.00 UTC|12.00|12.00.00|12.00.00 UTC|1/7/2026, 12.00|1 Jul 2026, 12.00|1 Juli 2026 pukul 12.00 UTC|1/7/2026, 12.00.00|1 Jul 2026, 12.00.00|1 Juli 2026 pukul 12.00.00 UTC`},
		{"2026-01-06T05:00:00", "Europe/London", `2026|Jan|Januari|J|Jan|Januari|Sel|Selasa|S|Sel|Selasa|S|M|Masehi|M|AM|GMT+0|6/1/2026|6 Jan 2026|6 Januari 2026|Selasa, 6 Januari 2026|05.00|05.00.00|5.00.00 GMT+0|05.00|05.00.00|5.00.00 GMT+0|6/1/2026, 05.00|6 Jan 2026, 05.00|6 Januari 2026 pukul 05.00 GMT+0|6/1/2026, 05.00.00|6 Jan 2026, 05.00.00|6 Januari 2026 pukul 5.00.00 GMT+0`},
		{"2026-04-11T05:00:00", "Pacific/Honolulu", `2026|Apr|April|A|Apr|April|Sab|Sabtu|S|Sab|Sabtu|S|M|Masehi|M|AM|HAST|11/4/2026|11 Apr 2026|11 April 2026|Sabtu, 11 April 2026|05.00|05.00.00|5.00.00 HAST|05.00|05.00.00|5.00.00 HAST|11/4/2026, 05.00|11 Apr 2026, 05.00|11 April 2026 pukul 05.00 HAST|11/4/2026, 05.00.00|11 Apr 2026, 05.00.00|11 April 2026 pukul 5.00.00 HAST`},
		{"2026-09-30T00:00:00", "Asia/Singapore", `2026|Sep|September|S|Sep|September|Rab|Rabu|R|Rab|Rabu|R|M|Masehi|M|AM|GMT+8|30/9/2026|30 Sep 2026|30 September 2026|Rabu, 30 September 2026|00.00|00.00.00|0.00.00 GMT+8|00.00|00.00.00|0.00.00 GMT+8|30/9/2026, 00.00|30 Sep 2026, 00.00|30 September 2026 pukul 00.00 GMT+8|30/9/2026, 00.00.00|30 Sep 2026, 00.00.00|30 September 2026 pukul 0.00.00 GMT+8`},
		{"2026-11-10T00:00:00", "Asia/Jakarta", `2026|Nov|November|N|Nov|November|Sel|Selasa|S|Sel|Selasa|S|M|Masehi|M|AM|WIB|10/11/2026|10 Nov 2026|10 November 2026|Selasa, 10 November 2026|00.00|00.00.00|0.00.00 WIB|00.00|00.00.00|0.00.00 WIB|10/11/2026, 00.00|10 Nov 2026, 00.00|10 November 2026 pukul 00.00 WIB|10/11/2026, 00.00.00|10 Nov 2026, 00.00.00|10 November 2026 pukul 0.00.00 WIB`},
	} {
		zone, err := time.LoadLocation(test.zone)
		if err != nil {
			t.Fatal(err)
		}
		at, err := time.ParseInLocation("2006-01-02T15:04:05", test.at, zone)
		if err != nil {
			t.Fatal(err)
		}
		for index, want := range strings.Split(test.want, "|") {
			if got := datetime.Token(at, tokens[index], datetime.Indonesian); got != want {
				t.Errorf("%s %s: %s = %q, want %q", test.at, test.zone, tokens[index], got, want)
			}
		}
	}
	for token, want := range map[string]string{"G": "SM", "GG": "Sebelum Masehi", "GGGGG": "SM"} {
		if got := datetime.Token(time.Date(-5, 6, 21, 0, 0, 0, 0, time.UTC), token, datetime.Indonesian); got != want {
			t.Errorf("%s = %q, want %q", token, got, want)
		}
	}
}

func TestALanguageThatIsNotHereIsRefused(t *testing.T) {
	for name, want := range map[string]datetime.Language{"": "en", "en": "en", "en-US": "en", "id": "id", "id-ID": "id", "ID": "id"} {
		if got, err := datetime.LanguageOf(name); err != nil || got != want {
			t.Errorf("%q = %q, %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"de", "en-GB", "indonesia", "in"} {
		if _, err := datetime.LanguageOf(name); err == nil || !strings.Contains(err.Error(), "'en' and 'id'") {
			t.Errorf("%q: %v, want it refused", name, err)
		}
	}
}
