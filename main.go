package main

import (
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
)

// MenuAction 用于将 macOS 原生菜单栏的动作通知前端，避免菜单与 WebView 快捷键冲突。
var MenuAction = mygo.NewEvent[string]("menu:action")

func emitMenuAction(win *mygo.Window, action string) {
	if win != nil {
		_ = MenuAction.Emit(win, action)
		return
	}
	_ = MenuAction.Broadcast(action)
}

type sendQueueQuitPrompt struct {
	title        string
	message      string
	detail       string
	confirmLabel string
}

// buildSendQueueQuitPrompt 组装退出时针对 queued / dispatching 延迟发送任务的确认文案。
// canceledQueued 为已原子取消并保留草稿的未到期任务数，inFlight 为仍在发送通道中的任务数。
func buildSendQueueQuitPrompt(canceledQueued, inFlight int) sendQueueQuitPrompt {
	switch {
	case canceledQueued > 0 && inFlight > 0:
		return sendQueueQuitPrompt{
			title:        "有邮件尚在撤销窗口内",
			message:      fmt.Sprintf("有 %d 封邮件尚在撤销窗口内，已安全保留至草稿箱，不会在退出后发出；另有 %d 封邮件正在发送通道中", canceledQueued, inFlight),
			detail:       "选择「退出应用」将中断在途发送并立即退出；选择「返回应用」可等待发送完成或继续编辑、重新发送草稿。",
			confirmLabel: "退出应用",
		}
	case canceledQueued > 0:
		return sendQueueQuitPrompt{
			title:        "有邮件尚在撤销窗口内",
			message:      fmt.Sprintf("有 %d 封邮件尚在撤销窗口内，已安全保留至草稿箱，不会在退出后发出", canceledQueued),
			detail:       "选择「退出应用」立即退出；选择「返回应用」可继续编辑或重新发送草稿。",
			confirmLabel: "退出应用",
		}
	case inFlight > 0:
		return sendQueueQuitPrompt{
			title:        "有邮件正在发送中",
			message:      fmt.Sprintf("有 %d 封邮件正在发送通道中，此时退出可能中断发送并导致结果未知", inFlight),
			detail:       "选择「返回应用」可等待发送完成后再退出；选择「仍然退出」将中断在途发送，草稿已保留。",
			confirmLabel: "仍然退出",
		}
	default:
		return sendQueueQuitPrompt{}
	}
}

func buildAppMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "Aura Mail",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				{
					ID:    "app-check-updates",
					Label: "检查更新…",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						emitMenuAction(win, "check-updates")
					},
				},
				mygo.Separator(),
				{
					ID:          "app-settings",
					Label:       "设置…",
					Accelerator: "CmdOrCtrl+,",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						emitMenuAction(win, "open-settings")
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleServices},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			},
		},
		{
			Label: "文件",
			Submenu: []*mygo.MenuItem{
				{
					ID:          "file-compose",
					Label:       "撰写新邮件",
					Accelerator: "CmdOrCtrl+N",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						emitMenuAction(win, "compose")
					},
				},
				{
					ID:          "file-sync",
					Label:       "同步邮件",
					Accelerator: "CmdOrCtrl+Shift+R",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						emitMenuAction(win, "sync")
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		{Role: mygo.RoleEditMenu},
		{
			Label: "显示",
			Submenu: []*mygo.MenuItem{
				{
					ID:          "view-search",
					Label:       "搜索邮件",
					Accelerator: "CmdOrCtrl+K",
					Click: func(_ *mygo.MenuItem, win *mygo.Window) {
						emitMenuAction(win, "search")
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleResetZoom},
				{Role: mygo.RoleZoomIn},
				{Role: mygo.RoleZoomOut},
				mygo.Separator(),
				{Role: mygo.RoleToggleFullScreen},
				mygo.Separator(),
				{Role: mygo.RoleToggleDevTools},
			},
		},
		{Role: mygo.RoleWindowMenu},
	})
}

func buildMainWindowOptions() mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:                "Aura Mail",
		Width:                1380,
		Height:               880,
		MinWidth:             960,
		MinHeight:            640,
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
		TitleBarHeight:       46,
		BackgroundColor:      "#f1f4f9",
		StateKey:             "main-window",
		// 页面缩放默认固定 100%，且不开放手势/滚轮缩放，避免残留非整数缩放导致 1x 屏文字发虚
		Page: mygo.PageOptions{
			ZoomFactor:  1,
			PinchZoom:   false,
			ZoomControl: false,
		},
		URL: "/",
	}
}

func main() {
	mygo.App.SetName("Aura Mail")

	mailService := newMailService()
	defer func() { _ = mailService.Close() }()

	mygo.Bind(&WorkspaceStore{})
	mygo.Bind(&ExchangeService{client: defaultExchangeHTTPClient()})
	mygo.Bind(mailService)
	mygo.Bind(newUpdaterService())

	var mainWin atomic.Pointer[mygo.Window]
	var quitting atomic.Bool
	var quitPrompting atomic.Bool
	bringMainWindowToFront := func() {
		win := mainWin.Load()
		if win == nil || win.IsDestroyed() {
			return
		}
		if win.IsMinimized() {
			win.Restore()
		}
		mygo.App.Show()
		win.Show()
		win.Focus()
	}
	menuBar := newMenuBarController(mailService, &mainWin, bringMainWindowToFront)

	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		// 退出保护：尚有处于撤销窗口内（queued）或发送通道中（dispatching）的邮件时先拦截并提示。
		if e.SessionEnding {
			mailService.CancelAllOnQuit()
			quitting.Store(true)
			return
		}
		if quitting.Load() {
			// 已由用户确认退出：兜底再清理一次，防止确认框期间新入队的任务被带出进程。
			mailService.CancelAllOnQuit()
			return
		}
		if quitPrompting.Load() {
			// 确认框弹出期间重复按 ⌘Q：维持拦截，避免绕过确认直接退出。
			e.PreventDefault()
			return
		}
		queued, dispatching := mailService.pendingSendQueueCounts()
		if queued == 0 && dispatching == 0 {
			quitting.Store(true)
			return
		}
		e.PreventDefault()
		canceled := mailService.CancelAllOnQuit()
		_, inFlight := mailService.pendingSendQueueCounts()
		if canceled == 0 && inFlight == 0 {
			quitting.Store(true)
			mygo.App.Quit()
			return
		}
		prompt := buildSendQueueQuitPrompt(canceled, inFlight)
		if !quitPrompting.CompareAndSwap(false, true) {
			return
		}
		// 对话框必须在 goroutine 中调用：OnBeforeQuit 运行在主线程，直接阻塞会卡住事件循环。
		go func() {
			defer quitPrompting.Store(false)
			result, err := mygo.Dialog.Message(mygo.MessageOptions{
				Type:               mygo.MessageWarning,
				Title:              prompt.title,
				Message:            prompt.message,
				Detail:             prompt.detail,
				Buttons:            []string{prompt.confirmLabel, "返回应用"},
				DefaultButton:      1,
				CancelButton:       1,
				DestructiveButtons: []int{0},
			})
			if err != nil {
				log.Printf("send-queue: 退出确认对话框失败: %v", err)
				return
			}
			if result.Button == 0 {
				quitting.Store(true)
				mygo.App.Quit()
			}
		}()
	})
	mygo.App.OnQuitCanceled(func() {
		quitting.Store(false)
	})
	mygo.App.OnQuit(func() {
		mailService.CancelAllOnQuit()
		menuBar.destroy()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			bringMainWindowToFront()
		}
	})
	mygo.App.OnNotificationClick(func(id string) {
		bringMainWindowToFront()
		messageID, ok := parseNotificationClickMessageID(id)
		if !ok {
			return
		}
		if mailService.notificationClicks.record(messageID) {
			if win := mainWin.Load(); win != nil && !win.IsDestroyed() {
				_ = NotificationClick.Emit(win, messageID)
			}
		}
	})

	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(buildAppMenu())

		win := mygo.NewWindow(buildMainWindowOptions())
		mainWin.Store(win)
		win.OnClose(func(e *mygo.CloseEvent) {
			settings, err := mailService.GetMenuBarSettings()
			if err != nil {
				settings = defaultMenuBarSettings()
			}
			switch decideMainWindowCloseAction(quitting.Load(), settings) {
			case mainWindowCloseHide:
				e.PreventDefault()
				win.Hide()
			case mainWindowCloseQuit:
				// 交由标准退出流程（OnBeforeQuit -> 关闭窗口 -> OnQuit -> 退出进程），
				// 既彻底退出不留无法唤回的进程，又防止退出被取消时窗口已被提前销毁。
				e.PreventDefault()
				mygo.App.Quit()
			}
		})

		// 屏幕页面默认右键菜单：编辑区保留原生编辑项，非编辑区去掉浏览器式的返回/重新加载/检查元素
		installNativeContextMenuPolicy(win.Page())

		// 拦截邮件正文沙箱 iframe 中点击的 http/https 外部链接，交由 macOS 默认浏览器安全打开
		win.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
			if parsed, err := url.Parse(strings.TrimSpace(req.URL)); err == nil &&
				(parsed.Scheme == "https" || parsed.Scheme == "http") {
				_ = mygo.Shell.OpenExternal(parsed.String())
			}
			return nil
		})

		mailService.EnableDesktopIntegration()
		menuBar.init()
		mailService.StartBackgroundSync()
		mailService.StartLocalMCPOnStartup()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
