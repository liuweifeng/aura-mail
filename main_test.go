package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func TestBuildAppMenuKeepsZoomRoles(t *testing.T) {
	menu := buildAppMenu()
	if menu == nil {
		t.Fatal("buildAppMenu() 不应返回 nil")
	}
	roles := map[mygo.MenuRole]bool{}
	for _, item := range menu.Items() {
		for _, sub := range item.Submenu {
			if sub.Role != "" {
				roles[sub.Role] = true
			}
		}
	}
	for _, want := range []mygo.MenuRole{mygo.RoleResetZoom, mygo.RoleZoomIn, mygo.RoleZoomOut} {
		if !roles[want] {
			t.Errorf("显示菜单缺少缩放角色 %q，无法重置页面缩放", want)
		}
	}
}

func TestBuildMainWindowOptionsDefaultsTo100PercentPageZoom(t *testing.T) {
	opts := buildMainWindowOptions()
	if opts.Page.ZoomFactor != 1 {
		t.Errorf("页面缩放默认应为 1（100%%），实际 %v", opts.Page.ZoomFactor)
	}
	if opts.Page.PinchZoom || opts.Page.ZoomControl {
		t.Errorf("不应默认开启手势/滚轮页面缩放（PinchZoom=%v, ZoomControl=%v）", opts.Page.PinchZoom, opts.Page.ZoomControl)
	}
	if opts.URL != "/" {
		t.Errorf("主窗口应加载应用根页面，实际 %q", opts.URL)
	}
}

func TestBuildAppMenuHasCheckUpdatesItem(t *testing.T) {
	menu := buildAppMenu()
	for _, item := range menu.Items() {
		for _, sub := range item.Submenu {
			if sub.ID != "app-check-updates" {
				continue
			}
			if sub.Label != "检查更新…" {
				t.Fatalf("检查更新菜单项文案应为「检查更新…」，实际 %q", sub.Label)
			}
			if sub.Click == nil {
				t.Fatal("检查更新菜单项缺少点击回调")
			}
			return
		}
	}
	t.Fatal("应用菜单缺少「检查更新…」入口")
}

func TestBuildSendQueueQuitPromptCoversQueuedAndDispatching(t *testing.T) {
	empty := buildSendQueueQuitPrompt(0, 0)
	if empty.title != "" || empty.message != "" || empty.confirmLabel != "" {
		t.Fatalf("无待发任务时不应生成退出确认文案：%+v", empty)
	}

	queuedOnly := buildSendQueueQuitPrompt(2, 0)
	if queuedOnly.title != "有邮件尚在撤销窗口内" ||
		!strings.Contains(queuedOnly.message, "2 封") ||
		!strings.Contains(queuedOnly.message, "草稿箱") ||
		!strings.Contains(queuedOnly.message, "不会在退出后发出") ||
		queuedOnly.confirmLabel != "退出应用" {
		t.Fatalf("queued 退出提示不符合预期：%+v", queuedOnly)
	}

	inFlightOnly := buildSendQueueQuitPrompt(0, 1)
	if inFlightOnly.title != "有邮件正在发送中" ||
		!strings.Contains(inFlightOnly.message, "发送通道中") ||
		!strings.Contains(inFlightOnly.message, "结果未知") ||
		inFlightOnly.confirmLabel != "仍然退出" {
		t.Fatalf("dispatching 退出提示不符合预期：%+v", inFlightOnly)
	}
	if !strings.Contains(inFlightOnly.detail, "返回应用") || !strings.Contains(inFlightOnly.detail, "草稿已保留") {
		t.Fatalf("dispatching 退出提示缺少返回/草稿说明：%+v", inFlightOnly)
	}

	both := buildSendQueueQuitPrompt(3, 2)
	if both.title != "有邮件尚在撤销窗口内" ||
		!strings.Contains(both.message, "3 封") ||
		!strings.Contains(both.message, "2 封") ||
		!strings.Contains(both.message, "发送通道中") ||
		!strings.Contains(both.detail, "中断在途发送") {
		t.Fatalf("queued+dispatching 退出提示应同时提示两类任务：%+v", both)
	}
}
