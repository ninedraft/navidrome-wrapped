package main_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
	"github.com/stretchr/testify/mock"
)

func TestRefreshPublishesSnapshots(t *testing.T) {
	ctx := t.Context()
	pool, err := storage.Open(filepath.Join(t.TempDir(), "wrapped.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close storage: %v", err)
		}
	})
	if err := migrator.Up(ctx, slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	queries := db.New(pool)
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"))
	reports.Register(mux, pool, queries)

	// The native PDK stubs share these mocks across callbacks.
	mocks := []*mock.Mock{&pdk.PDKMock.Mock, &host.SchedulerMock.Mock, &host.UsersMock.Mock,
		&host.ScrobbleRetrieverMock.Mock, &host.MatcherMock.Mock, &host.SubsonicAPIMock.Mock, &host.HTTPMock.Mock}
	for _, stub := range mocks {
		t.Cleanup(func() { *stub = mock.Mock{} })
	}
	const endpoint = "https://wrapped.example.com/api/v1/reports"
	for key, value := range map[string]string{
		"ingest_url": endpoint, "ingest_token": "test-token", "report_timezone": "Asia/Nicosia", "report_year": "2025",
	} {
		pdk.PDKMock.On("GetConfig", key).Return(value, true).Twice()
	}
	pdk.PDKMock.On("Log", pdk.LogInfo, mock.Anything).Return().Twice()
	pdk.PDKMock.On("Log", pdk.LogDebug, mock.Anything).Return().Times(3)
	pdk.PDKMock.On("Log", pdk.LogWarn, mock.Anything).Return().Twice()
	host.SchedulerMock.On("ScheduleRecurring", "0 4 * * *", "", "nightly").Return("nightly", nil).Once()
	host.SchedulerMock.On("ScheduleOneTime", int32(1), "", "on-load").Return("on-load", nil).Once()

	plugin := wrapped.WrappedPlugin{}
	if err := plugin.OnInit(); err != nil {
		t.Fatal(err)
	}

	users := []host.User{{UserName: "alice"}, {UserName: "bob"}}
	host.UsersMock.On("GetUsers").Return(users, nil).Once()
	host.UsersMock.On("GetUsers").Return([]host.User{users[0], users[1], {UserName: "empty"}}, nil).Once()
	from := time.Date(2024, time.December, 31, 22, 0, 0, 0, time.UTC)
	until := time.Date(2025, time.November, 30, 22, 0, 0, 0, time.UTC)
	bounds := host.ScrobbleOptions{
		FromTimestamp: new(from.Unix()),
		ToTimestamp:   new(until.Unix() - 1),
	}
	plays := []host.ScrobbleRef{{MediaFileID: "track", SubmissionTime: until.Unix() - 1}}
	song := []types.SongRef{{ID: "track"}}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=mf-track&u=alice").
		Return("image/png", cover.Bytes(), nil).Once()
	host.SubsonicAPIMock.On("CallRaw", "getCoverArt?id=mf-track&u=bob").
		Return("", nil, nil).Once()
	for _, user := range users {
		host.ScrobbleRetrieverMock.On("GetScrobbles", user.UserName, bounds).Return(plays, nil, nil).Once()
		host.MatcherMock.On("MatchSongs", song, host.MatchOptions{Username: user.UserName}).
			Return([]*types.Track{{ID: "track", Title: "Last November play"}}, nil).Once()
	}
	next := bounds
	next.Offset = 1
	host.ScrobbleRetrieverMock.On("GetScrobbles", "alice", bounds).Return(plays, &next, nil).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "alice", next).Return(nil, nil, errors.New("page failed")).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "bob", bounds).Return(plays, nil, nil).Once()
	host.MatcherMock.On("MatchSongs", song, host.MatchOptions{Username: "bob"}).
		Return(nil, errors.New("lookup failed")).Once()
	host.ScrobbleRetrieverMock.On("GetScrobbles", "empty", bounds).Return(nil, nil, nil).Once()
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

	read := func(username string) []byte {
		t.Helper()
		id, err := queries.GetListenerUUID(ctx, username)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/reports/"+id+"/2025/report.json", nil)
		req.Header.Set("Remote-User", username)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("read report for %q returned %d: %s", username, res.Code, res.Body)
		}
		return res.Body.Bytes()
	}
	callback := scheduler.SchedulerCallbackRequest{ScheduleID: "on-load"}
	if err := plugin.OnCallback(callback); err != nil {
		t.Fatal(err)
	}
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
	if len(rankings) != 1 || len(rankings[0].CoverBlobID) == 0 {
		t.Fatal("track cover was not stored")
	}
	for _, report := range [][]byte{alice, bob} {
		if !bytes.Contains(report, []byte(`"total_plays":1`)) || !bytes.Contains(report, []byte("Last November play")) {
			t.Fatalf("unexpected listening report: %s", report)
		}
	}
	if err := plugin.OnCallback(callback); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(alice, read("alice")) || !bytes.Equal(bob, read("bob")) {
		t.Fatal("a failed refresh replaced a previously published snapshot")
	}
	if empty := read("empty"); !bytes.Contains(empty, []byte(`"total_plays":0`)) {
		t.Fatalf("unexpected empty report: %s", empty)
	}
	for _, stub := range mocks {
		stub.AssertExpectations(t)
	}
}
