// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestTimeGroupRun runs the two clock members.
//
// `time.now()` only checks a range (between 1700000000 and 2000000000) - its value changes on every call,
// so a test with a fixed expectation fails quickly; the reason for the range sits next to the assertion, and the two bounds are replaced when they expire.
// `time.elapsed()` checks that time really advances: a second reading taken after the start is no smaller than the start.
func TestTimeGroupRun(t *testing.T) {
	got, code := run(t, `let start:float = time.elapsed()
let total:int = 0

for (i:int from 0 until 100) {
    total = total + i
}

console.print(total)
console.print(time.elapsed() >= start)
let now:int = time.now()
console.print(now > 1700000000, now < 2000000000)
console.print(time.elapsed() - start >= 0.0)
`)
	want := "4950\ntrue\ntrue true\ntrue\n"
	if got != want || code != 0 {
		t.Fatalf("time 那两条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestTimeCalendar checks `time.calendar(seconds)`: seconds are split into the built-in `Calendar` fields in UTC.
//
// Expected strings come from a separate algorithm (general UTC decomposition), not from this routine itself -
// a mismatch means a division or subtraction in the routine is wrong. Negative seconds, 1900 and 2100 (century years that are not leap),
// and 2000 (a leap century year) are kept in the cases: floor division and leap days are easiest to get wrong there.
// `weekday` uses 0 for Monday; 1970-01-01 was a Thursday, so it returns 3.
func TestTimeCalendar(t *testing.T) {
	got, code := run(t, `
let a:Calendar = time.calendar(0)
console.print(a.year, a.month, a.day, a.hour, a.minute, a.second, a.weekday)
let b:Calendar = time.calendar(-1)
console.print(b.year, b.month, b.day, b.hour, b.minute, b.second, b.weekday)
let c:Calendar = time.calendar(951782400)
console.print(c.year, c.month, c.day, c.weekday)
let d:Calendar = time.calendar(-2208988800)
console.print(d.year, d.month, d.day, d.weekday)
let e:Calendar = time.calendar(4104144000)
console.print(e.year, e.month, e.day, e.hour, e.weekday)
let f:Calendar = time.calendar(-62135596800)
console.print(f.year, f.month, f.day, f.weekday)
console.print(time.calendar(1762867925))
`)
	want := "1970 1 1 0 0 0 3\n" +
		"1969 12 31 23 59 59 2\n" +
		"2000 2 29 1\n" +
		"1900 1 1 0\n" +
		"2100 1 20 16 2\n" +
		"1 1 1 0\n" +
		"Calendar { year: 2025, month: 11, day: 11, hour: 13, minute: 32, second: 5, weekday: 1 }\n"
	if got != want || code != 0 {
		t.Fatalf("拆出来的年月日时分秒与星期不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestTimeCalendarFreesIt checks that both blocks are released: the name catching the result releases it at end of scope, and a bare
// statement must release it too (the latter follows the "uncaught value destroyed at end of statement" rule).
//
// Before the fix the catching side leaked 64 bytes per round - lowering a declaration copied the block just built by the routine,
// leaving the original with no destructor; skipping the copy when the initializer is already the freshly created block brings it to zero.
// 20,000 rounds measured: 1,280,256 before the fix, 200 now; the discarded-statement path has always been 200.
func TestTimeCalendarFreesIt(t *testing.T) {
	for _, one := range []struct{ name, src string }{
		{"名字接住", `
for (i:int from 0 until 20000) {
    let c:Calendar = time.calendar(1762867925)
}
`},
		{"一句丢掉", `
for (i:int from 0 until 20000) {
    time.calendar(1762867925);
}
`},
	} {
		if used := heapAt(t, one.src); used > 4000 {
			t.Errorf("%s：两万圈峰值 %d 字节，那一块大概还没人拆", one.name, used)
		}
	}
}

// TestTimeFormatUtc pins format_utc: a literal format string is expanded at check time, with six tokens taking their
// values from the 1970 UTC epoch, two-digit fields padded with a leading 0, and all other bytes copied verbatim. Non-literal formats are refused by the checker.
func TestTimeFormatUtc(t *testing.T) {
	got, code := run(t, `
console.print(time.format_utc(0, "yyyy-MM-dd HH:mm:ss"))
console.print(time.format_utc(86400, "yyyy/MM/dd"))
console.print(time.format_utc(0, "HH时mm分"))
`)
	want := "1970-01-01 00:00:00\n1970/01/02\n00时00分\n"
	if got != want || code != 0 {
		t.Fatalf("format_utc 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if err := compileErr("let pat:string = \"yyyy\"\nconsole.print(time.format_utc(0, pat))\n"); err == nil ||
		!strings.Contains(err.Error(), "time.format_utc requires a string literal format") {
		t.Fatalf("non-literal format should be rejected: err=%v", err)
	}
}
