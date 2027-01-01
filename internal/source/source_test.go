package source

import (
	"testing"

	"govjob-tracker/internal/config"
)

func TestParseHTMLSkipsNoise(t *testing.T) {
	page := `<nav><a href="/x">Recruitment navigation link</a></nav><table>
	<tr><th>Post</th></tr>
	<tr><td>ICRB</td><td>Scientist Engineer SC</td><td><a href="a.pdf">View</a></td></tr>
	<tr><td>ICRB</td><td>Scientist Engineer SC</td><td><a href="a.pdf">View</a></td></tr></table>
	<footer><a href="/y">Footer recruitment link</a></footer>`
	s := config.Source{Name: "t", Item: "table tr, a[href*='/']", Title: "td:nth-child(2)",
		BaseURL: "https://example.gov.in/careers/list.html"}
	jobs, err := ParseHTML(s, []byte(page))
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%v err=%v", jobs, err)
	}
	if jobs[0].RawURL != "https://example.gov.in/careers/a.pdf" {
		t.Fatal(jobs[0].RawURL)
	}
}

func TestParseJSON(t *testing.T) {
	body := `{"data":[{"id":1,"headline":"CGL Notice","createdAt":"2026-12-30T10:00:00Z",
	"attachments":[{"path":"uploads\\n\\cgl.pdf"}]}]}`
	s := config.Source{ItemsPath: "data", TitleKey: "headline", DateKey: "createdAt",
		BaseURL: "https://ssc.gov.in/home/notice-board", FileBase: "https://ssc.gov.in/api/attachment/"}
	jobs, err := ParseJSON(s, []byte(body))
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if jobs[0].RawURL != "https://ssc.gov.in/api/attachment/uploads/n/cgl.pdf" {
		t.Fatal(jobs[0].RawURL)
	}
}
