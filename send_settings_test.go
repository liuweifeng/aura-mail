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

	// 旧配置缺少提醒字段时应回落默认开启，非法缓冲时长回落默认 8 秒
	if _, err := store.db.Exec(
		`INSERT OR REPLACE INTO app_meta (key, value) VALUES ('send_settings', ?)`,
		`{"undoSendSeconds":5}`,
	); err != nil {
		t.Fatalf("写入旧版发信设置失败：%v", err)
	}
	legacy := store.GetSendSettings()
	if legacy.UndoSendSeconds != 5 || !legacy.WarnMissingAttachment || !legacy.WarnExternalRecipients {
		t.Fatalf("旧版配置缺少字段时应保留默认提醒开关：%+v", legacy)
	}
	if _, err := store.db.Exec(
		`INSERT OR REPLACE INTO app_meta (key, value) VALUES ('send_settings', ?)`,
		`{"undoSendSeconds":7,"warnMissingAttachment":false,"warnExternalRecipients":true}`,
	); err != nil {
		t.Fatalf("写入非法缓冲时长配置失败：%v", err)
	}
	normalized := store.GetSendSettings()
	if normalized.UndoSendSeconds != 8 || normalized.WarnMissingAttachment || !normalized.WarnExternalRecipients {
		t.Fatalf("异常缓冲时长应回落 8 秒并保留开关值：%+v", normalized)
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
