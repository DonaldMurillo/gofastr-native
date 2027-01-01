package featuresnative

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/quickactions"
	"github.com/DonaldMurillo/gofastr-native/device/spotlight"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const surfacesPath = "/features/surfaces"

var (
	surfacesMu         sync.Mutex
	surfacesLiveActive bool
	surfacesLastAdded  string
)

func surfacesRoute() nativeui.Route {
	const serviceID = "surfaces"
	progress := 0.65

	interactiveWidget := nativeui.ServiceRequest{
		ID: serviceID,
		Widget: &widgets.Request{
			Operation: widgets.Publish,
			Snapshot: &widgets.Snapshot{
				Title: "GoFastr Tasks",
				Text:  "2 tasks due today",
				Route: surfacesPath,
				Items: []widgets.Item{
					{ID: "ship", Title: "Ship widgets", Subtitle: "Lock Screen + Actions"},
					{ID: "siri", Title: "Test Siri phrases", Subtitle: "Background + Dialog"},
				},
				Actions: []widgets.Action{
					{ID: "open-surfaces", Label: "Surfaces", Route: surfacesPath, Icon: "bolt", Style: "primary"},
					{ID: "open-widget", Label: "Summary", Route: "/features/widgets", Icon: "pin"},
				},
				Accessory: &widgets.Accessory{
					Inline:   "2 tasks due",
					Label:    "Tasks",
					Value:    "65%",
					Progress: &progress,
					Icon:     "check",
				},
			},
		},
	}

	namedFeedWidget := nativeui.ServiceRequest{
		ID: serviceID,
		Widget: &widgets.Request{
			Operation: widgets.Publish,
			Kind:      "tasks",
			Snapshot: &widgets.Snapshot{
				Title: "Tasks Feed",
				Text:  "Selectable from Edit Widget on iOS 17+",
				Route: surfacesPath,
				Items: []widgets.Item{
					{ID: "feed-1", Title: "Review PR", Subtitle: "Ready for merge"},
				},
			},
		},
	}

	publishQuickActions := nativeui.ServiceRequest{
		ID: serviceID,
		QuickActions: &quickactions.Request{
			Operation: quickactions.Publish,
			Items: []quickactions.Item{
				{ID: "surfaces", Title: "System Surfaces", Subtitle: "Widgets & Siri", Icon: "star", Route: surfacesPath},
				{ID: "widgets", Title: "Home-screen Widget", Icon: "pin", Route: "/features/widgets"},
				{ID: "live", Title: "Live Activity", Subtitle: "Dynamic Island", Icon: "play", Route: surfacesPath + "?live=1"},
			},
		},
	}

	clearQuickActions := nativeui.ServiceRequest{
		ID:           serviceID,
		QuickActions: &quickactions.Request{Operation: quickactions.Clear},
	}

	publishSpotlight := nativeui.ServiceRequest{
		ID: serviceID,
		Spotlight: &spotlight.Request{
			Operation: spotlight.Publish,
			Domain:    "task",
			Items: []spotlight.Item{
				{ID: "task-ship", Title: "Ship iOS widgets", Subtitle: "Home, Lock Screen & Actions", Keywords: []string{"widget", "ios"}, Route: surfacesPath + "?item=task-ship"},
				{ID: "task-siri", Title: "Try Siri quick add", Subtitle: "Background App Intent", Keywords: []string{"siri", "shortcut"}, Route: surfacesPath + "?item=task-siri"},
			},
		},
	}

	clearSpotlight := nativeui.ServiceRequest{
		ID:        serviceID,
		Spotlight: &spotlight.Request{Operation: spotlight.Clear, Domain: "task"},
	}

	return nativeui.Route{
		Path: surfacesPath,
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			surfacesMu.Lock()
			if req.Values["live"] == "1" {
				surfacesLiveActive = true
			} else if req.Values["live"] == "0" {
				surfacesLiveActive = false
			}
			liveOn := surfacesLiveActive
			lastAdded := surfacesLastAdded
			surfacesMu.Unlock()

			status := "Publish interactive widgets, multi-kind feeds, quick actions, Spotlight entities, and Live Activity buttons."
			if lastAdded != "" {
				status = "Last Siri quick-add: " + lastAdded
			} else if item := req.Values["item"]; item != "" {
				status = "Opened item from Spotlight/Widget: " + item
			}

			var live *nativeui.LiveActivity
			if liveOn {
				live = &nativeui.LiveActivity{
					ID:            "focus-session",
					Title:         "GoFastr Focus",
					Subtitle:      "Active",
					Body:          "Widgets, Siri & Controls demo running",
					Badge:         "2",
					LeadingIcon:   "sparkle",
					TrailingIcon:  "clock",
					AccentHex:     "#34D399",
					Route:         surfacesPath,
					AlertRevision: "v1",
					Actions: []nativeui.LiveActivityAction{
						{ID: "open", Label: "Open", Icon: "app", Route: surfacesPath, Style: "primary"},
						{ID: "stop", Label: "Stop", Icon: "stop", Route: surfacesPath + "?live=0", Style: "destructive"},
					},
				}
			}

			liveLabel := "Start Live Activity"
			if liveOn {
				liveLabel = "Stop Live Activity"
			}
			return nativeui.Screen{
				Title:        "System surfaces",
				Text:         status,
				LiveActivity: live,
				Actions: []nativeui.Action{
					{ID: "publish-widget", Label: "Publish interactive widget", Primary: true},
					{ID: "publish-feed", Label: "Publish named feed widget"},
					{ID: "publish-quick-actions", Label: "Publish quick actions"},
					{ID: "clear-quick-actions", Label: "Clear quick actions"},
					{ID: "publish-spotlight", Label: "Publish Spotlight entities"},
					{ID: "clear-spotlight", Label: "Clear Spotlight entities"},
					{ID: "toggle-live", Label: liveLabel},
					{ID: "quick_add", Label: "Quick add task"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"publish-widget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &interactiveWidget}, nil
			},
			"publish-feed": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &namedFeedWidget}, nil
			},
			"publish-quick-actions": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &publishQuickActions}, nil
			},
			"clear-quick-actions": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &clearQuickActions}, nil
			},
			"publish-spotlight": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &publishSpotlight}, nil
			},
			"clear-spotlight": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &clearSpotlight}, nil
			},
			"toggle-live": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				surfacesMu.Lock()
				surfacesLiveActive = !surfacesLiveActive
				active := surfacesLiveActive
				surfacesMu.Unlock()
				if active {
					return nativeui.Result{Announcement: "Live Activity enabled."}, nil
				}
				return nativeui.Result{Announcement: "Live Activity stopped."}, nil
			},
			"quick_add": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				title := strings.TrimSpace(req.Values["title"])
				if title == "" {
					title = "Sample task"
				}
				priority := req.Values["priority"]
				if priority == "" {
					priority = "normal"
				}
				entry := fmt.Sprintf("%s (%s)", title, priority)
				surfacesMu.Lock()
				surfacesLastAdded = entry
				surfacesMu.Unlock()
				return nativeui.Result{Announcement: "Added " + entry + "."}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			serviceID: func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				switch {
				case result.Status != nativeui.EffectCompleted:
					return nativeui.Result{Announcement: fmt.Sprintf("System surface %s.", result.Status)}, nil
				case result.Widget != nil:
					return nativeui.Result{Announcement: fmt.Sprintf("Widget published: %t.", result.Widget.Published)}, nil
				case result.QuickActions != nil:
					return nativeui.Result{Announcement: fmt.Sprintf("Quick actions count: %d.", result.QuickActions.Count)}, nil
				case result.Spotlight != nil:
					return nativeui.Result{Announcement: fmt.Sprintf("Spotlight items indexed: %d.", result.Spotlight.Count)}, nil
				default:
					return nativeui.Result{Announcement: "System surface updated."}, nil
				}
			},
		},
	}
}
