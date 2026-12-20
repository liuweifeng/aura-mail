package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

func TestOutboxIdempotentMergeAndRevisionCAS(t *testing.T) {
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	defer store.Close()

	acc := Account{ID: "acc-outbox-cas", Label: "测试", Email: "me@example.test", Provider: ProviderExchangeGraph, Endpoint: "https://graph.example.test", AuthMode: "oauth"}
	_ = store.UpsertAccount(acc)
	folder := Folder{ID: "fld-1", AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox"}
	_ = store.UpsertFolders([]Folder{folder})
	msg := MessageSummary{ID: "msg-cas-1", AccountID: acc.ID, FolderID: folder.ID, RemoteID: "m1", Subject: "CAS 测试", SenderEmail: "a@example.test"}
	_ = store.UpsertMessageSummaries([]MessageSummary{msg})

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).UnixMilli()
	rev1, err := store.UpsertPendingStatusWrite(acc.ID, msg.ID, outboxFieldRead, encodeOutboxBool(true), "net down", now)
	if err != nil || rev1 != 1 {
		t.Fatalf("首次入队失败：rev=%d err=%v", rev1, err)
	}
	rev2, err := store.UpsertPendingStatusWrite(acc.ID, msg.ID, outboxFieldRead, encodeOutboxBool(false), "net down", now)
	if err != nil || rev2 != 2 {
		t.Fatalf("二次覆盖入队失败：rev=%d err=%v", rev2, err)
	}
	rev3, err := store.UpsertPendingStatusWrite(acc.ID, msg.ID, outboxFieldRead, encodeOutboxBool(true), "net down", now)
	if err != nil || rev3 != 3 {
		t.Fatalf("三次覆盖入队失败：rev=%d err=%v", rev3, err)
	}

	items, err := store.ListAllPendingStatusWrites(acc.ID)
	if err != nil || len(items) != 1 || items[0].Revision != 3 {
		t.Fatalf("同 (message_id, field) 应合并为 1 条且 revision=3：%+v err=%v", items, err)
	}

	// 模拟旧 revision 消费完成：CAS 不得误删最新的 revision=3 记录
	if err := store.CompletePendingStatusWriteIfRevision(msg.ID, outboxFieldRead, rev1); err != nil {
		t.Fatalf("CAS 删除报错：%v", err)
	}
	if left, _ := store.ListAllPendingStatusWrites(acc.ID); len(left) != 1 || left[0].Revision != 3 {
		t.Fatalf("旧 revision 完成不应误删新 revision：%+v", left)
	}

	// 匹配最新 revision 才允许删除
	if err := store.CompletePendingStatusWriteIfRevision(msg.ID, outboxFieldRead, rev3); err != nil {
		t.Fatalf("匹配最新 revision 删除失败：%v", err)
	}
	if left, _ := store.ListAllPendingStatusWrites(acc.ID); len(left) != 0 {
		t.Fatalf("队列应已清空：%+v", left)
	}
}

func TestOutboxOfflineQueueAndAutoFlushOnSync(t *testing.T) {
	var failWrites atomic.Bool
	failWrites.Store(true)

	var mu sync.Mutex
	serverRead := false
	serverFlag := "notFlagged"
	serverCats := []string{"旧标签"}
	var gotReads []bool
	var gotFlags []string
	var gotCats [][]string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/mailFolders") && !strings.Contains(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "inbox-1", "displayName": "收件箱", "unreadItemCount": 1, "totalItemCount": 1, "wellKnownName": "inbox"},
				},
			})
		case strings.Contains(r.URL.Path, "/messages/m-1") && r.Method == http.MethodPatch:
			if failWrites.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"message":"temporary unavailable"}}`))
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if v, ok := body["isRead"].(bool); ok {
				serverRead = v
				gotReads = append(gotReads, v)
			}
			if fl, ok := body["flag"].(map[string]any); ok {
				if st, ok := fl["flagStatus"].(string); ok {
					serverFlag = st
					gotFlags = append(gotFlags, st)
				}
			}
			if cats, ok := body["categories"].([]any); ok {
				next := make([]string, 0, len(cats))
				for _, c := range cats {
					if s, ok := c.(string); ok {
						next = append(next, s)
					}
				}
				serverCats = next
				gotCats = append(gotCats, next)
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "m-1"})
		case strings.Contains(r.URL.Path, "/messages"):
			mu.Lock()
			sr, sf, sc := serverRead, serverFlag, append([]string(nil), serverCats...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{
						"id":                 "m-1",
						"subject":            "离线写回闭环测试",
						"from":               map[string]any{"emailAddress": map[string]any{"name": "同事", "address": "peer@example.test"}},
						"receivedDateTime":   "2026-12-20T08:00:00Z",
						"isRead":             sr,
						"flag":               map[string]any{"flagStatus": sf},
						"categories":         sc,
						"bodyPreview":        "测试弱网离线写回",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	defer store.Close()

	creds := newCredentialStoreWithBackend(newMemorySecretBackend())
	acc := Account{
		ID:           "acc-graph-outbox",
		Label:        "Graph 测试",
		Email:        "me@example.test",
		Provider:     ProviderExchangeGraph,
		Endpoint:     srv.URL,
		AuthMode:     "oauth",
		ReadOnlyMode: false,
	}
	_ = store.UpsertAccount(acc)
	_ = creds.SaveAccountSecret(acc.ID, AccountSecret{AuthMode: "oauth", AccessToken: "tok-test"})

	svc := &MailService{
		store:       store,
		creds:       creds,
		graphClient: newGraphClient(srv.Client()),
	}

	ctx := context.Background()
	if _, err := svc.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("首次同步失败：%v", err)
	}
	msgs, _ := svc.ListMessages(MessageListQuery{AccountID: acc.ID, View: "inbox"})
	if len(msgs) != 1 {
		t.Fatalf("期望 1 封邮件，实际 %d", len(msgs))
	}
	msgID := msgs[0].ID

	// 断网/503 期间依次执行已读、星标、分类标签更新：均应本地生效 + 入队 + 返回含「自动重试」提示的错误
	if err := svc.SetMessageRead(ctx, msgID, true); err == nil || !strings.Contains(err.Error(), "自动重试") {
		t.Fatalf("已读失败应入队并提示自动重试，实际：%v", err)
	}
	if starred, err := svc.ToggleLocalStar(ctx, msgID); !starred || err == nil || !strings.Contains(err.Error(), "自动重试") {
		t.Fatalf("星标失败应保留本地 true 并入队：starred=%v err=%v", starred, err)
	}
	if cats, err := svc.UpdateMessageCategories(ctx, msgID, []string{"重要", "待办"}); len(cats) != 2 || err == nil || !strings.Contains(err.Error(), "自动重试") {
		t.Fatalf("分类失败应保留本地新标签并入队：cats=%v err=%v", cats, err)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 3 {
		t.Fatalf("应有 3 条待同步记录，实际：%d %+v", len(pending), pending)
	}

	// 服务器恢复但仍返回旧状态（未读/无星标/旧标签）：触发 SyncAccount 后不得覆盖本地，且结束自动补写清空队列
	failWrites.Store(false)
	if _, err := svc.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("恢复后 SyncAccount 失败：%v", err)
	}

	after, _ := store.GetMessageSummary(msgID)
	if !after.IsRead || !after.LocalStarred || strings.Join(after.Categories, ",") != "重要,待办" {
		t.Fatalf("同步后本地最新状态不得被服务器旧状态覆盖：%+v", after)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("联网同步后待同步队列应全部清空，实际：%+v", pending)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotReads) != 1 || !gotReads[0] || len(gotFlags) != 1 || gotFlags[0] != "flagged" || len(gotCats) != 1 {
		t.Fatalf("服务器未收到完整补写：reads=%v flags=%v cats=%v", gotReads, gotFlags, gotCats)
	}
}

func TestOutboxIMAPCategoriesMergeRemovedFlags(t *testing.T) {
	svc, imapSrv, smtpSrv := newIMAPTestService(t, imapTestCaps())
	imapSrv.append(t, "INBOX", "From: peer@example.test\nTo: me@example.test\nSubject: 标签测试\nMessage-ID: <cat-outbox-1@example.test>\n\nbody\n", imap.Flag("CatA"))
	acc := connectIMAPTestAccount(t, svc, imapSrv, smtpSrv)
	ctx := context.Background()

	msgs, _ := svc.ListMessages(MessageListQuery{AccountID: acc.ID, View: "inbox"})
	if len(msgs) != 1 {
		t.Fatalf("期望 1 封邮件，实际 %d", len(msgs))
	}
	msgID := msgs[0].ID

	// 模拟离线连续改标签：CatA -> CatB -> CatC
	store, _ := svc.ensureStore()
	nowMs := time.Now().UnixMilli()
	_, _ = store.UpsertPendingStatusWrite(acc.ID, msgID, outboxFieldCategories, encodeOutboxCategories([]string{"CatB"}, []string{"CatA"}), "offline", nowMs)
	_, _ = store.UpsertPendingStatusWrite(acc.ID, msgID, outboxFieldCategories, encodeOutboxCategories([]string{"CatC"}, []string{"CatB"}), "offline", nowMs)

	items, _ := store.ListAllPendingStatusWrites(acc.ID)
	if len(items) != 1 {
		t.Fatalf("连续改标签应合并为 1 条记录，实际：%d", len(items))
	}
	payload, err := decodeOutboxCategories(items[0].PayloadJSON)
	if err != nil {
		t.Fatalf("解码分类载荷失败：%v", err)
	}
	removedSet := map[string]bool{}
	for _, r := range payload.Removed {
		removedSet[r] = true
	}
	if !removedSet["CatA"] || !removedSet["CatB"] {
		t.Fatalf("连续改分类的 Removed 集合必须同时保留 CatA 与 CatB，实际：%+v", payload)
	}
	if flushed := svc.flushPendingStatusWrites(ctx, acc.ID); flushed != 1 {
		t.Fatalf("期望补写成功 1 条，实际：%d", flushed)
	}
	after, _ := store.GetMessageSummary(msgID)
	if strings.Join(after.Categories, ",") != "CatC" {
		t.Fatalf("补写后本地标签应为 CatC，实际：%v", after.Categories)
	}
	srvMsgs := imapTestServerMessages(t, imapSrv, "INBOX")
	gotSrv, ok := srvMsgs["<cat-outbox-1@example.test>"]
	if !ok || len(gotSrv.Categories) != 1 || !strings.EqualFold(gotSrv.Categories[0], "CatC") {
		t.Fatalf("补写后服务器端应精确仅保留 CatC（移除 CatA 与 CatB），实际：%v", gotSrv.Categories)
	}
}

func TestBatchSetReadQueuesAllWithoutShortCircuit(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"service down"}}`))
	}))
	defer srv.Close()

	store, _ := openMailStore(t.TempDir())
	defer store.Close()
	creds := newCredentialStoreWithBackend(newMemorySecretBackend())
	acc := Account{ID: "acc-batch-outbox", Label: "批量", Email: "me@example.test", Provider: ProviderExchangeGraph, Endpoint: srv.URL, AuthMode: "oauth"}
	_ = store.UpsertAccount(acc)
	_ = creds.SaveAccountSecret(acc.ID, AccountSecret{AuthMode: "oauth", AccessToken: "tok"})
	folder := Folder{ID: "fld-b", AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox", UnreadCount: 3}
	_ = store.UpsertFolders([]Folder{folder})

	ids := []string{"mb-1", "mb-2", "mb-3"}
	for _, id := range ids {
		_ = store.UpsertMessageSummaries([]MessageSummary{{ID: id, AccountID: acc.ID, FolderID: folder.ID, RemoteID: id, Subject: id, IsRead: false}})
	}

	svc := &MailService{store: store, creds: creds, graphClient: newGraphClient(srv.Client())}
	if err := svc.BatchSetRead(context.Background(), BatchReadInput{MessageIDs: ids, IsRead: true}); err == nil {
		t.Fatalf("批量回写失败应返回错误")
	}
	for _, id := range ids {
		m, _ := store.GetMessageSummary(id)
		if !m.IsRead {
			t.Fatalf("第 1 封失败后不应中断剩余邮件本地标已读：%s", id)
		}
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 3 {
		t.Fatalf("3 封邮件应全部入队，实际：%d", len(pending))
	}
}

func TestOutboxNonRetryableAndBackoffDrop(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusUnauthorized)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"error":{"message":"err"}}`))
	}))
	defer srv.Close()

	store, _ := openMailStore(t.TempDir())
	defer store.Close()
	creds := newCredentialStoreWithBackend(newMemorySecretBackend())
	acc := Account{ID: "acc-backoff", Label: "退避", Email: "me@example.test", Provider: ProviderExchangeGraph, Endpoint: srv.URL, AuthMode: "oauth"}
	_ = store.UpsertAccount(acc)
	_ = creds.SaveAccountSecret(acc.ID, AccountSecret{AuthMode: "oauth", AccessToken: "tok"})
	folder := Folder{ID: "fld-bo", AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox"}
	_ = store.UpsertFolders([]Folder{folder})
	msg := MessageSummary{ID: "msg-bo", AccountID: acc.ID, FolderID: folder.ID, RemoteID: "r1", Subject: "退避"}
	_ = store.UpsertMessageSummaries([]MessageSummary{msg})

	curTime := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := &MailService{
		store:       store,
		creds:       creds,
		graphClient: newGraphClient(srv.Client()),
		outboxNowFn: func() time.Time { return curTime },
	}

	// 401 永久错误绝不入队
	if err := svc.SetMessageRead(context.Background(), msg.ID, true); err == nil || strings.Contains(err.Error(), "自动重试") {
		t.Fatalf("401 永久错误不应提示自动重试：%v", err)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("401 永久错误不应入队：%+v", pending)
	}

	// 503 可重试错误进入指数退避，达到 outboxMaxAttempts 后自动放弃
	status.Store(http.StatusServiceUnavailable)
	_ = svc.SetMessageRead(context.Background(), msg.ID, false)
	for i := 1; i <= outboxMaxAttempts; i++ {
		if flushed := svc.flushPendingStatusWrites(context.Background(), acc.ID); flushed != 0 {
			t.Fatalf("503 期间不应计为成功")
		}
		curTime = curTime.Add(20 * time.Minute)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("达到最大重试上限 %d 后应自动放弃并清理记录：%+v", outboxMaxAttempts, pending)
	}
}

func TestOutboxReadOnlyModeAndDraftOnlySafety(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	store, _ := openMailStore(t.TempDir())
	defer store.Close()
	creds := newCredentialStoreWithBackend(newMemorySecretBackend())
	acc := Account{ID: "acc-ro", Label: "只读", Email: "me@example.test", Provider: ProviderExchangeGraph, Endpoint: srv.URL, AuthMode: "oauth", ReadOnlyMode: false}
	_ = store.UpsertAccount(acc)
	_ = creds.SaveAccountSecret(acc.ID, AccountSecret{AuthMode: "oauth", AccessToken: "tok"})
	folder := Folder{ID: "fld-ro", AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox"}
	_ = store.UpsertFolders([]Folder{folder})
	msg := MessageSummary{ID: "msg-ro", AccountID: acc.ID, FolderID: folder.ID, RemoteID: "r1", Subject: "只读"}
	_ = store.UpsertMessageSummaries([]MessageSummary{msg})

	svc := &MailService{store: store, creds: creds, graphClient: newGraphClient(srv.Client())}

	// 先制造 1 条待同步状态，随后打开只读保护锁应立即清空队列
	_ = svc.SetMessageRead(context.Background(), msg.ID, true)
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 1 {
		t.Fatalf("预期已入队 1 条，实际：%d", len(pending))
	}
	if _, err := svc.UpdateAccountProfile(UpdateAccountProfileInput{AccountID: acc.ID, Label: "只读", ReadOnlyMode: true}); err != nil {
		t.Fatalf("切换只读锁失败：%v", err)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("打开只读锁应立即清空队列：%+v", pending)
	}
	// 只读模式下再修改状态也不得入队
	if err := svc.SetMessageRead(context.Background(), msg.ID, false); err != nil {
		t.Fatalf("只读模式下仅更新本地不应报错：%v", err)
	}
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("只读模式下不得入队：%+v", pending)
	}

	// 验证 SendMail / DeleteMessage 失败绝不进入 pending_status_writes
	_, _ = svc.UpdateAccountProfile(UpdateAccountProfileInput{AccountID: acc.ID, Label: "读写", ReadOnlyMode: false})
	_ = svc.SendMail(context.Background(), SendMailInput{AccountID: acc.ID, To: []string{"to@example.test"}, Subject: "测试发信", Body: "hi"})
	_ = svc.DeleteMessage(context.Background(), msg.ID)
	if pending, _ := store.ListAllPendingStatusWrites(acc.ID); len(pending) != 0 {
		t.Fatalf("发送或删除邮件绝不得进入 pending_status_writes：%+v", pending)
	}
}

func TestUpdateMessageCategoriesEASStatus8HintAndSyncLocalReadGuard(t *testing.T) {
	// 1. UpdateMessageCategories 命中 EAS Status 8 时应统一附加「本地已更新」「暂未同步到服务器」「自动重试」提示
	srv, _ := newEASStatus8Server(t, "", false)
	defer srv.Close()
	f := newStatus8Fixture(t, srv.URL)
	f.svc.easClient = newEASClient(srv.Client())
	f.svc.markTransportActive(f.acc.ID, "eas", time.Minute)

	cats, err := f.svc.UpdateMessageCategories(context.Background(), f.msg.ID, []string{"跟进中"})
	if len(cats) != 1 || cats[0] != "跟进中" {
		t.Fatalf("本地标签应更新为跟进中，实际：%v", cats)
	}
	if err == nil || !strings.Contains(err.Error(), "本地已更新") || !strings.Contains(err.Error(), "暂未同步到服务器") || !strings.Contains(err.Error(), "自动重试") {
		t.Fatalf("UpdateMessageCategories 应统一 withEASWriteHintQueued 提示，实际：%v", err)
	}

	// 2. 验证 fetchFolderPageDualWithPersist 在 SyncKey=0 清空旧 EAS 映射前捕获本地已读并在入库后恢复
	syncSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.Header().Set("MS-ASProtocolVersions", "14.1")
			w.WriteHeader(http.StatusOK)
			return
		}
		raw, _ := ioReadAllLimit(r)
		tree, _ := wbxmlDecode(raw)
		writeWB := func(node *wbNode) {
			b, _ := wbxmlEncode(node)
			w.Header().Set("Content-Type", "application/vnd.ms-sync.wbxml")
			_, _ = w.Write(b)
		}
		switch r.URL.Query().Get("Cmd") {
		case "FolderSync":
			writeWB(wbElem(cpFolderHierarchy, "FolderSync",
				wbText(cpFolderHierarchy, "Status", "1"),
				wbElem(cpFolderHierarchy, "Changes",
					wbElem(cpFolderHierarchy, "Add",
						wbText(cpFolderHierarchy, "ServerId", "17"),
						wbText(cpFolderHierarchy, "ParentId", "0"),
						wbText(cpFolderHierarchy, "DisplayName", "收件箱"),
						wbText(cpFolderHierarchy, "Type", "2"),
					),
				),
			))
		case "Sync":
			col := tree.child("Collections").child("Collection")
			reqSK := strings.TrimSpace(col.childText("SyncKey"))
			if reqSK == "0" {
				writeWB(wbElem(cpAirSync, "Sync",
					wbElem(cpAirSync, "Collections",
						wbElem(cpAirSync, "Collection",
							wbText(cpAirSync, "SyncKey", "sk-1"),
							wbText(cpAirSync, "CollectionId", "17"),
							wbText(cpAirSync, "Status", "1"),
						),
					),
				))
				return
			}
			// 服务器仍返回未读（Read=0）
			writeWB(wbElem(cpAirSync, "Sync",
				wbElem(cpAirSync, "Collections",
					wbElem(cpAirSync, "Collection",
						wbText(cpAirSync, "SyncKey", "sk-2"),
						wbText(cpAirSync, "CollectionId", "17"),
						wbText(cpAirSync, "Status", "1"),
						wbElem(cpAirSync, "Commands",
							wbElem(cpAirSync, "Add",
								wbText(cpAirSync, "ServerId", "17:99"),
								wbElem(cpAirSync, "ApplicationData",
									wbText(cpEmail, "Subject", easStatus8Subject),
									wbText(cpEmail, "From", easStatus8Sender+" <"+easStatus8SenderEmail+">"),
									wbText(cpEmail, "DateReceived", "2026-02-03T09:15:27.431Z"),
									wbText(cpEmail, "Read", "0"),
								),
							),
						),
					),
				),
			))
		}
	}))
	defer syncSrv.Close()

	f2 := newStatus8Fixture(t, syncSrv.URL)
	f2.svc.easClient = newEASClient(syncSrv.Client())
	f2.svc.markTransportActive(f2.acc.ID, "eas", time.Minute)
	// 本地标记已读（无队列记录，纯粹靠 captureLocalReadOverEASTargets 保护）
	_ = f2.store.MarkLocalRead(f2.msg.ID, true)

	if _, err := f2.svc.SyncFolder(context.Background(), f2.acc.ID, f2.folder.ID); err != nil {
		t.Fatalf("EAS SyncFolder 失败：%v", err)
	}
	after, _ := f2.store.GetMessageSummary(f2.msg.ID)
	if !after.IsRead {
		t.Fatalf("EAS SyncFolder 清空旧映射重同步后，本地已读状态不得被服务器旧未读覆盖：%+v", after)
	}

	// 验证 fetchEASOlderBatch 同样在清空映射前捕获并恢复本地已读
	_ = f2.store.UpdateFolderCursor(f2.folder.ID, "", false)
	if _, err := f2.svc.fetchEASOlderBatch(context.Background(), f2.store, f2.acc, AccountSecret{Username: "u", Password: "p", DeviceID: "dev", ProtocolVersion: "14.1"}, f2.folder, "17"); err != nil {
		t.Fatalf("fetchEASOlderBatch 失败：%v", err)
	}
	afterOlder, _ := f2.store.GetMessageSummary(f2.msg.ID)
	if !afterOlder.IsRead {
		t.Fatalf("fetchEASOlderBatch 重同步后，本地已读状态不得被服务器旧未读覆盖：%+v", afterOlder)
	}
}

func ioReadAllLimit(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	buf := make([]byte, 0, 1024)
	tmp := make([]byte, 1024)
	for {
		n, err := r.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if err != nil {
			break
		}
	}
	return buf, nil
}
