package main_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
	"github.com/stretchr/testify/mock"
)

func TestCallbackEnqueueFailures(t *testing.T) {
	mocks := []*mock.Mock{&pdk.PDKMock.Mock, &host.TaskMock.Mock, &host.UsersMock.Mock}
	for _, stub := range mocks {
		t.Cleanup(func() { *stub = mock.Mock{} })
	}
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("UTC", true).Once()
	pdk.PDKMock.On("GetConfig", "report_year").Return("2025", true).Once()
	pdk.PDKMock.On("Log", pdk.LogInfo, mock.MatchedBy(func(line string) bool {
		return strings.Contains(line, "assigned=3 queued=1 failed=2") && !strings.Contains(line, "alice")
	})).Return().Once()
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "alice"}, {UserName: "bob"}, {UserName: "carol"}}, nil).Once()
	first, last := errors.New("first failure"), errors.New("last failure")
	host.TaskMock.On("Enqueue", "refresh", []byte(`{"username":"alice","year":2025}`)).Return("", first).Once()
	host.TaskMock.On("Enqueue", "refresh", []byte(`{"username":"bob","year":2025}`)).Return("job", nil).Once()
	host.TaskMock.On("Enqueue", "refresh", []byte(`{"username":"carol","year":2025}`)).Return("", last).Once()

	err := (wrapped.WrappedPlugin{}).OnCallback(scheduler.SchedulerCallbackRequest{ScheduleID: "on-load"})
	if err == nil || err.Error() != "enqueue Wrapped refresh failed for 2 of 3 assigned listeners" {
		t.Fatalf("callback error = %v, want both listener failures", err)
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}
}

func TestRefreshPublishesSnapshots(t *testing.T) {
	ctx := t.Context()
	pool := testdb.Open(t)
	queries := db.New(pool)
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"), time.Now)
	identity, err := auth.New("proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	reports.Register(mux, pool, queries, identity)

	// The native PDK stubs share these mocks across callbacks.
	mocks := []*mock.Mock{&pdk.PDKMock.Mock, &host.TaskMock.Mock, &host.SchedulerMock.Mock, &host.UsersMock.Mock,
		&host.ScrobbleRetrieverMock.Mock, &host.MatcherMock.Mock, &host.SubsonicAPIMock.Mock, &host.HTTPMock.Mock}
	for _, stub := range mocks {
		t.Cleanup(func() { *stub = mock.Mock{} })
	}
	endpoint := testIngestURL()
	for key, value := range map[string]string{
		"ingest_url": endpoint, "ingest_token": "test-token",
	} {
		pdk.PDKMock.On("GetConfig", key).Return(value, true).Times(6)
	}
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("Asia/Nicosia", true).Times(8)
	pdk.PDKMock.On("GetConfig", "report_year").Return("2025", true).Twice()
	pdk.PDKMock.On("Log", pdk.LogInfo, mock.Anything).Return().Twice()
	pdk.PDKMock.On("Log", pdk.LogDebug, mock.MatchedBy(func(line string) bool {
		return strings.HasPrefix(line, "Wrapped refresh upload accepted year=2025 duration_ms=")
	})).Run(func(args mock.Arguments) { t.Log(args.String(1)) }).Return().Times(3)
	pdk.PDKMock.On("Log", pdk.LogWarn, mock.Anything).Return().Times(3)
	host.TaskMock.On("CreateQueue", "refresh", host.QueueConfig{Concurrency: 1}).Return(nil).Once()
	host.SchedulerMock.On("ScheduleRecurring", "0 4 * * *", "", "nightly").Return("nightly", nil).Once()
	host.SchedulerMock.On("ScheduleOneTime", int32(1), "", "on-load").Return("on-load", nil).Once()

	plugin := wrapped.WrappedPlugin{}
	if err := plugin.OnInit(); err != nil {
		t.Fatal(err)
	}

	users := []host.User{{UserName: "alice"}, {UserName: "bob"}}
	assigned := append(slices.Clone(users), host.User{UserName: "rejected"}, host.User{UserName: "empty"})
	queued := append(slices.Clone(assigned), host.User{UserName: "removed"})
	host.UsersMock.On("GetUsers").Return(users, nil).Times(3)
	host.UsersMock.On("GetUsers").Return(queued, nil).Once()
	host.UsersMock.On("GetUsers").Return(assigned, nil).Times(len(queued))
	var jobs []taskworker.TaskExecuteRequest
	for _, user := range queued {
		payload := fmt.Appendf(nil, `{"username":%q,"year":2025}`, user.UserName)
		calls := 1
		if slices.Contains(users, user) {
			calls++
		}
		host.TaskMock.On("Enqueue", "refresh", payload).Return(user.UserName, nil).
			Run(func(args mock.Arguments) {
				jobs = append(jobs, taskworker.TaskExecuteRequest{QueueName: "refresh", Payload: args.Get(1).([]byte)})
			}).Times(calls)
	}
	from := time.Date(2024, time.December, 31, 22, 0, 0, 0, time.UTC)
	until := time.Date(2025, time.November, 30, 22, 0, 0, 0, time.UTC)
	bounds := host.ScrobbleOptions{
		FromTimestamp: new(from.Unix()),
		ToTimestamp:   new(until.Unix() - 1),
	}
	plays := []host.ScrobbleRef{{MediaFileID: "track", SubmissionTime: until.Unix() - 1}}
	missing := host.ScrobbleRef{MediaFileID: "missing", SubmissionTime: until.Unix() - 1}
	songs := []types.SongRef{{ID: "track"}, {ID: "missing"}}
	track := &types.Track{ID: "track", Title: "Last November play", AlbumID: "album", Album: "Album"}
	next := bounds
	next.Offset = 1
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	var albumCover bytes.Buffer
	if err := jpeg.Encode(&albumCover, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=mf-track&size=512&u=alice").
		Return("image/png", cover.Bytes(), nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=al-album&size=512&u=alice").
		Return("image/jpeg", albumCover.Bytes(), nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=mf-track&size=512&u=bob").
		Return("", nil, nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=al-album&size=512&u=bob").
		Return("image/png", []byte("invalid cover"), nil).Once()
	for _, user := range users {
		host.ScrobbleRetrieverMock.On("GetScrobbles", user.UserName, bounds).Return(plays, &next, nil).Once()
		host.ScrobbleRetrieverMock.On("GetScrobbles", user.UserName, next).Return(append(plays, missing), nil, nil).Once()
		host.MatcherMock.On("MatchSongs", songs, host.MatchOptions{Username: user.UserName}).
			Return([]*types.Track{track, nil}, nil).Once()
	}
	host.ScrobbleRetrieverMock.On("GetScrobbles", "alice", bounds).Return(plays, &next, nil).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "alice", next).Return(nil, nil, errors.New("page failed with token test-token")).Once()
	longPage := []host.ScrobbleRef{plays[0], missing}
	longBatch := slices.Clone(songs)
	for i := range 99 {
		id := strconv.Itoa(i)
		longPage = append(longPage, host.ScrobbleRef{MediaFileID: id, SubmissionTime: until.Unix() - 1})
		longBatch = append(longBatch, types.SongRef{ID: id})
	}
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", bounds).Return(longPage, nil, nil).Once()
	host.MatcherMock.On("MatchSongs", longBatch[:100], host.MatchOptions{Username: "bob"}).
		Return(make([]*types.Track, 100), nil).Once()
	host.MatcherMock.On("MatchSongs", longBatch[100:], host.MatchOptions{Username: "bob"}).
		Return(nil, errors.New("lookup failed with token test-token")).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "rejected", bounds).Return(nil, nil, nil).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "empty", bounds).Return(nil, nil, nil).Once()
	host.HTTPMock.On("Send", mock.MatchedBy(func(upload host.HTTPRequest) bool {
		return bytes.Contains(upload.Body, []byte(`"navidrome_username":"rejected"`))
	})).Return(&host.HTTPResponse{StatusCode: http.StatusUnauthorized}, nil).Once()
	host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: http.StatusNoContent}, nil).
		Run(func(args mock.Arguments) {
			upload := args.Get(0).(host.HTTPRequest)
			req := httptest.NewRequestWithContext(ctx, upload.Method, upload.URL, bytes.NewReader(upload.Body))
			for key, value := range upload.Headers {
				req.Header.Set(key, value)
			}
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			if res.Code != http.StatusNoContent {
				t.Fatalf("ingest returned %d: %s", res.Code, res.Body)
			}
		}).Times(3)

	get := func(path, username string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set("Remote-User", username)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("GET %s for %q returned %d, want %d", path, username, res.Code, status)
		}
		return res
	}
	read := func(username string) []byte {
		t.Helper()
		id, err := queries.GetListenerUUID(ctx, username)
		if err != nil {
			t.Fatal(err)
		}
		return get("/api/v1/reports/"+id+"/2025/report.json", username, http.StatusOK).Body.Bytes()
	}
	callback := scheduler.SchedulerCallbackRequest{ScheduleID: "on-load"}
	if err := plugin.OnCallback(callback); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != len(users) {
		t.Fatalf("queued %d jobs, want %d", len(jobs), len(users))
	}
	for _, job := range jobs {
		if _, err := plugin.OnTaskExecute(job); err != nil {
			t.Fatal(err)
		}
	}
	jobs = nil
	alice, bob := read("alice"), read("bob")
	aliceID, err := queries.GetListenerUUID(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	rankings, err := queries.ListReportRankings(ctx, db.ListReportRankingsParams{
		ListenerUUID: aliceID, Year: 2025, NavidromeUsername: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rankings) != 2 || rankings[0].Kind != "album" || rankings[1].Kind != "track" {
		t.Fatal("expected one album and one track ranking")
	}
	page := get("/wrapped/"+aliceID+"/2025", "alice", http.StatusOK).Body.Bytes()
	for i, mimeType := range []string{"image/jpeg", "image/png"} {
		entry := rankings[i]
		if entry.Plays != 2 {
			t.Errorf("%s ranking has %d plays, want 2", entry.Kind, entry.Plays)
		}
		if len(entry.CoverBlobID) == 0 {
			t.Fatalf("%s cover was not stored", entry.Kind)
		}
		path := "/api/v1/reports/" + aliceID + "/2025/covers/" + hex.EncodeToString(entry.CoverBlobID)
		if !bytes.Contains(page, []byte(`src="`+path+`"`)) {
			t.Errorf("owner's report is missing the %s cover", entry.Kind)
		}
		res := get(path, "alice", http.StatusOK)
		if got := res.Header().Get("Content-Type"); got != mimeType {
			t.Errorf("%s cover Content-Type = %q, want %q", entry.Kind, got, mimeType)
		}
		get(path, "bob", http.StatusNotFound)
	}
	for _, report := range [][]byte{alice, bob} {
		if !bytes.Contains(report, []byte(`"total_plays":3`)) ||
			!bytes.Contains(report, []byte(`"unresolved_plays":1`)) ||
			!bytes.Contains(report, []byte(`"unique_tracks":2`)) ||
			!bytes.Contains(report, []byte("Last November play")) {
			t.Fatalf("unexpected listening report: %s", report)
		}
	}
	if err := plugin.OnCallback(callback); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != len(queued) {
		t.Fatalf("queued %d jobs, want %d", len(jobs), len(queued))
	}
	wantErrors := []string{
		`refresh Wrapped report for 2025: fetch scrobbles failed`,
		`refresh Wrapped report for 2025: match scrobbled tracks failed`,
		`refresh Wrapped report for 2025: upload snapshot: ingest returned HTTP 401`,
	}
	for i, job := range jobs {
		result, err := plugin.OnTaskExecute(job)
		switch {
		case i < len(wantErrors):
			if err == nil || err.Error() != wantErrors[i] {
				t.Errorf("job %d returned %v, want %q", i, err, wantErrors[i])
			}
		case queued[i].UserName == "removed":
			if err != nil || result != "skipped: listener no longer assigned" {
				t.Errorf("removed listener returned %q, %v", result, err)
			}
		default:
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if !bytes.Equal(alice, read("alice")) || !bytes.Equal(bob, read("bob")) {
		t.Fatal("a failed refresh replaced a previously published snapshot")
	}
	if empty := read("empty"); !bytes.Contains(empty, []byte(`"total_plays":0`)) {
		t.Fatalf("unexpected empty report: %s", empty)
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
		*stub = mock.Mock{}
	}

	// Queue a backfill for both existing listeners, then remove Alice before
	// either worker starts. Her old report must remain available to her.
	jobs = nil
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("Asia/Nicosia", true).Twice()
	pdk.PDKMock.On("GetConfig", "report_year").Return("2025", true).Once()
	pdk.PDKMock.On("GetConfig", "ingest_url").Return(endpoint, true).Once()
	pdk.PDKMock.On("GetConfig", "ingest_token").Return("test-token", true).Once()
	pdk.PDKMock.On("Log", pdk.LogInfo, mock.Anything).Return().Once()
	pdk.PDKMock.On("Log", pdk.LogDebug, mock.Anything).Return().Once()
	host.UsersMock.On("GetUsers").Return(users, nil).Once()
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "bob"}}, nil).Twice()
	for _, user := range users {
		payload := fmt.Appendf(nil, `{"username":%q,"year":2025}`, user.UserName)
		host.TaskMock.On("Enqueue", "refresh", payload).Return(user.UserName, nil).
			Run(func(args mock.Arguments) {
				jobs = append(jobs, taskworker.TaskExecuteRequest{QueueName: "refresh", Payload: args.Get(1).([]byte)})
			}).Once()
	}
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", bounds).Return(plays, &next, nil).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", next).Return(append(plays, missing), nil, nil).Once()
	host.MatcherMock.On("MatchSongs", songs, host.MatchOptions{Username: "bob"}).Return([]*types.Track{track, nil}, nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=mf-track&size=512&u=bob").Return("", nil, nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=al-album&size=512&u=bob").Return("", nil, nil).Once()
	host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: http.StatusNoContent}, nil).Once()
	if err := plugin.OnCallback(callback); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("queued %d backfill jobs, want 2", len(jobs))
	}
	if result, err := plugin.OnTaskExecute(jobs[0]); err != nil || result != "skipped: listener no longer assigned" {
		t.Fatalf("opted-out listener returned %q, %v", result, err)
	}
	if result, err := plugin.OnTaskExecute(jobs[1]); err != nil || result != "" {
		t.Fatalf("assigned listener returned %q, %v", result, err)
	}
	if !bytes.Equal(alice, read("alice")) {
		t.Fatal("opting out changed the previously published report")
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}

	for _, stub := range mocks {
		*stub = mock.Mock{}
	}
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "bob"}}, nil).Once()
	pdk.PDKMock.On("GetConfig", "ingest_url").Return(endpoint, true).Once()
	pdk.PDKMock.On("GetConfig", "ingest_token").Return("test-token", true).Once()
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("Asia/Nicosia", true).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", bounds).Return(longPage, nil, nil).Once()
	host.MatcherMock.On("MatchSongs", longBatch[:100], host.MatchOptions{Username: "bob"}).
		Return(make([]*types.Track, 100), nil).Once()
	host.MatcherMock.On("MatchSongs", longBatch[100:], host.MatchOptions{Username: "bob"}).
		Return([]*types.Track{}, nil).Once()
	pdk.PDKMock.On("Log", pdk.LogWarn, mock.Anything).Return().Once()
	if _, err := plugin.OnTaskExecute(jobs[1]); err == nil {
		t.Fatal("mismatched Matcher response accepted")
	}
	host.HTTPMock.AssertNotCalled(t, "Send", mock.Anything)
	if !bytes.Equal(bob, read("bob")) {
		t.Fatal("mismatched Matcher response replaced the previous snapshot")
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}

	// An upload failure for an existing listener must leave the saved report
	// intact, and host errors must not expose credentials to the task runner.
	for _, stub := range mocks {
		*stub = mock.Mock{}
	}
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "bob"}}, nil).Once()
	pdk.PDKMock.On("GetConfig", "ingest_url").Return(endpoint, true).Once()
	pdk.PDKMock.On("GetConfig", "ingest_token").Return("test-token", true).Once()
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("Asia/Nicosia", true).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", bounds).Return(nil, nil, nil).Once()
	host.HTTPMock.On("Send", mock.Anything).Return(nil, errors.New("test-token fixture-password")).Twice()
	var logs []string
	pdk.PDKMock.On("Log", pdk.LogWarn, mock.Anything).Once().Run(func(args mock.Arguments) {
		logs = append(logs, args.String(1))
	}).Return()
	_, err = plugin.OnTaskExecute(jobs[1])
	if err == nil || !strings.Contains(err.Error(), "HTTP transport failed on retry") {
		t.Fatalf("upload failure returned %v", err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "duration_ms=") || !strings.Contains(logs[0], "upload snapshot: HTTP transport failed on retry") {
		t.Fatalf("expected a refresh failure diagnostic, got %v", logs)
	}
	t.Log(logs[0])
	for _, output := range append(logs, err.Error()) {
		if strings.Contains(output, "test-token") || strings.Contains(output, "fixture-password") {
			t.Fatal("upload failure exposed a fixture credential")
		}
	}
	if !bytes.Equal(bob, read("bob")) {
		t.Fatal("failed upload replaced the previously published report")
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}
}

func TestWorkerFiveThousandIDs(t *testing.T) {
	// These shared native PDK mocks do not model WASM or host call latency.
	mocks := []*mock.Mock{&pdk.PDKMock.Mock, &host.UsersMock.Mock, &host.ScrobbleRetrieverMock.Mock,
		&host.MatcherMock.Mock, &host.SubsonicAPIMock.Mock, &host.HTTPMock.Mock}
	for _, stub := range mocks {
		t.Cleanup(func() { *stub = mock.Mock{} })
	}
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "listener"}}, nil).Once()
	pdk.PDKMock.On("GetConfig", "ingest_url").Return(testIngestURL(), true).Once()
	pdk.PDKMock.On("GetConfig", "ingest_token").Return("test-token", true).Once()
	pdk.PDKMock.On("GetConfig", "report_timezone").Return("UTC", true).Once()
	pdk.PDKMock.On("Log", pdk.LogDebug, mock.Anything).Return().Once()

	plays := make([]host.ScrobbleRef, 5000)
	for i := range plays {
		plays[i] = host.ScrobbleRef{MediaFileID: strconv.Itoa(i), SubmissionTime: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC).Unix()}
	}
	host.ScrobbleRetrieverMock.On("GetScrobbles", "listener", mock.Anything).Return(plays, nil, nil).Once()
	for batch := range 50 {
		songs := make([]types.SongRef, 100)
		tracks := make([]*types.Track, 100)
		for i := range songs {
			id := strconv.Itoa(batch*100 + i)
			songs[i] = types.SongRef{ID: id}
			tracks[i] = &types.Track{ID: id, Title: "Fixture track"}
		}
		host.MatcherMock.On("MatchSongs", songs, host.MatchOptions{Username: "listener"}).Return(tracks, nil).Once()
	}
	host.SubsonicAPIMock.On("CallRaw", mock.Anything).Return("", nil, nil).Times(20)
	host.HTTPMock.On("Send", mock.MatchedBy(func(request host.HTTPRequest) bool {
		return bytes.Contains(request.Body, []byte(`"total_plays":5000`)) &&
			bytes.Contains(request.Body, []byte(`"unique_tracks":5000`))
	})).Return(&host.HTTPResponse{StatusCode: http.StatusNoContent}, nil).Once()

	start := time.Now()
	_, err := (wrapped.WrappedPlugin{}).OnTaskExecute(taskworker.TaskExecuteRequest{
		QueueName: "refresh", Payload: []byte(`{"username":"listener","year":2025}`),
	})
	t.Logf("native mocked 5,000-ID worker: %s (excludes real WASM and host latency)", time.Since(start))
	if err != nil {
		t.Fatal(err)
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}
}
