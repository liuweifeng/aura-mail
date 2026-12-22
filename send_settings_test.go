package main

import "testing"

func TestSendSettingsPersistenceAndNormalization(t *testing.T) {
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	defer store.Close()

	def := store.GetSendSettings()
	if def.UndoSendSeconds != 8 || !def.WarnMissingAttachment || !def.WarnExternalRecipients {
		t.Fatalf("默认发信设置不符合预期：%+v", def)
	}

	saved, err := store.SaveSendSettings(SendSettings{
		UndoSendSeconds:        30,
		WarnMissingAttachment:  false,
		WarnExternalRecipients: true,
	})
	if err != nil {
		t.Fatalf("保存发信设置失败：%v", err)
	}
	if saved.UndoSendSeconds != 8 {
		t.Fatalf("非法缓冲时长应回落 8 秒，实际=%d", saved.UndoSendSeconds)
	}

	loaded := store.GetSendSettings()
	if loaded.UndoSendSeconds != 8 || loaded.WarnMissingAttachment || !loaded.WarnExternalRecipients {
		t.Fatalf("重新读取的发信设置与保存不一致：%+v", loaded)
	}

	for _, allowed := range []int{0, 5, 8, 10} {
		if _, err := store.SaveSendSettings(SendSettings{
			UndoSendSeconds:        allowed,
			WarnMissingAttachment:  true,
			WarnExternalRecipients: false,
		}); err != nil {
			t.Fatalf("保存允许值 %d 失败：%v", allowed, err)
		}
		if got := store.GetSendSettings(); got.UndoSendSeconds != allowed {
			t.Fatalf("允许值 %d 未能原样保存，实际=%d", allowed, got.UndoSendSeconds)
		}
	}

	svc := &MailService{store: store}
	if _, err := svc.UpdateSendSettings(SendSettings{
		UndoSendSeconds:        5,
		WarnMissingAttachment:  true,
		WarnExternalRecipients: true,
	}); err != nil {
		t.Fatalf("服务层更新发信设置失败：%v", err)
	}
	if got, err := svc.GetSendSettings(); err != nil || got.UndoSendSeconds != 5 {
		t.Fatalf("服务层读取发信设置异常：err=%v got=%+v", err, got)
	}
}
