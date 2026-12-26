package core

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/lotekrelay/icebath/v2"
	protocolv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
)

// Widgets are the widgets the server lists and the widgets open in the window.
type Widgets struct {
	// Listed are the widgets the profile has, the built-in ones first
	Listed []*extensionsv1.Widget
	// Open are the widgets the window shows, in the order it opened them
	Open []Widget
}

// Widget is one widget the window shows.
type Widget struct {
	// Key tells one shown widget from another
	Key string
	// Listed is the widget's entry in the server's widget list
	Listed *extensionsv1.Widget
	// View is what the widget rendered last, nil until its first view arrived
	View *protocolv1.WidgetView
	// Problem is why the widget's last call failed, empty once a later call worked
	Problem string
}

// Modal reports whether the widget takes every key until it closes.
func (w Widget) Modal() bool {
	return w.Listed.GetSpec().GetMode() == protocolv1.Mode_MODE_MODAL
}

// WidgetKey returns the key that tells widget apart from the profile's other widgets.
func WidgetKey(widget *extensionsv1.Widget) string {
	return widget.GetExtension() + "\x00" + widget.GetKey()
}

// showing keeps active and in-flight widget runs for the window.
type showing struct {
	mu      sync.Mutex
	closed  bool
	gen     map[string]uint64
	cancels map[string]context.CancelFunc
	runs    map[string]*icebath.WidgetRun
}

func (a *App) widgetCurrent(key string, gen uint64) bool {
	a.shows.mu.Lock()
	defer a.shows.mu.Unlock()
	return !a.shows.closed && a.shows.gen[key] == gen
}

// followWidgets follows the profile's widget list and closes each shown widget that left it.
func (a *App) followWidgets(c *icebath.Client) {
	go func() {
		_ = c.FollowWidgets(a.ctx, icebath.ListFollow{}, func(listed []*extensionsv1.Widget) {
			a.shows.mu.Lock()
			var left []string
			for key, run := range a.shows.runs {
				if !run.Listed(listed) {
					left = append(left, key)
				}
			}
			a.shows.mu.Unlock()
			for _, key := range left {
				a.CloseWidget(key)
			}
			a.Widgets.Update(func(w Widgets) Widgets {
				w.Listed = listed
				return w
			})
		})
	}()
}

// FindWidget returns the listed widget of extension with the key or the slash command name id, or nil when the profile has no such widget.
func (a *App) FindWidget(extension, id string) *extensionsv1.Widget {
	for _, widget := range a.Widgets.Get().Listed {
		if (extension == "" || widget.GetExtension() == extension) && (widget.GetKey() == id || widget.GetSpec().GetId() == id) {
			return widget
		}
	}
	return nil
}

// ShowWidget opens widget with argument at cols by rows cells, replacing any existing open run for the same key.
func (a *App) ShowWidget(widget *extensionsv1.Widget, argument string, cols, rows int) {
	c := a.client.Load()
	if c == nil || widget == nil {
		return
	}
	key := WidgetKey(widget)
	a.shows.mu.Lock()
	if a.shows.closed {
		a.shows.mu.Unlock()
		return
	}
	if a.shows.gen == nil {
		a.shows.gen = map[string]uint64{}
	}
	if a.shows.cancels == nil {
		a.shows.cancels = map[string]context.CancelFunc{}
	}
	if a.shows.runs == nil {
		a.shows.runs = map[string]*icebath.WidgetRun{}
	}
	a.shows.gen[key]++
	gen := a.shows.gen[key]
	oldCancel := a.shows.cancels[key]
	oldRun := a.shows.runs[key]
	delete(a.shows.runs, key)
	ctx, cancel := context.WithCancel(a.ctx)
	a.shows.cancels[key] = cancel
	a.shows.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldRun != nil {
		oldRun.Close()
	}
	a.Widgets.Update(func(w Widgets) Widgets {
		open := slices.DeleteFunc(slices.Clone(w.Open), func(existing Widget) bool { return existing.Key == key })
		w.Open = append(open, Widget{Key: key, Listed: widget})
		return w
	})
	go func() {
		defer cancel()
		set := func(change func(*Widget)) {
			if !a.widgetCurrent(key, gen) {
				return
			}
			a.Widgets.Update(func(w Widgets) Widgets {
				w.Open = slices.Clone(w.Open)
				for i := range w.Open {
					if w.Open[i].Key == key {
						change(&w.Open[i])
					}
				}
				return w
			})
		}
		run, err := c.OpenWidget(ctx, widget, icebath.WidgetOptions{
			Argument: argument, Cols: max(1, cols), Rows: max(1, rows),
			Viewed: func(view *protocolv1.WidgetView) {
				set(func(w *Widget) { w.View, w.Problem = view, "" })
			},
			Failed: func(err error) {
				set(func(w *Widget) { w.Problem = Said(err) })
			},
		})
		if err != nil {
			a.shows.mu.Lock()
			current := !a.shows.closed && a.shows.gen[key] == gen
			if current {
				delete(a.shows.cancels, key)
			}
			a.shows.mu.Unlock()
			if !current {
				return
			}
			a.drop(key)
			var usage *icebath.WidgetUsageError
			if errors.As(err, &usage) {
				a.Notify(Note{Tone: ToneInfo, Title: a.Words.Get().T("Widget"), Text: usage.Error()})
			} else {
				a.Fail(a.Words.Get().T("Widget"), err)
			}
			return
		}
		a.shows.mu.Lock()
		current := !a.shows.closed && a.shows.gen[key] == gen
		if current {
			a.shows.runs[key] = run
		}
		a.shows.mu.Unlock()
		if !current {
			run.Close()
			return
		}
		<-run.Done()
		a.shows.mu.Lock()
		held := !a.shows.closed && a.shows.gen[key] == gen && a.shows.runs[key] == run
		if held {
			delete(a.shows.runs, key)
			delete(a.shows.cancels, key)
		}
		a.shows.mu.Unlock()
		if held {
			a.drop(key)
		}
	}()
}

// drop takes the widget key out of the widgets the window shows.
func (a *App) drop(key string) {
	a.Widgets.Update(func(w Widgets) Widgets {
		w.Open = slices.DeleteFunc(slices.Clone(w.Open), func(open Widget) bool { return open.Key == key })
		return w
	})
}

// run returns the run for the shown widget key, or nil when the window does not show it.
func (a *App) run(key string) *icebath.WidgetRun {
	a.shows.mu.Lock()
	defer a.shows.mu.Unlock()
	return a.shows.runs[key]
}

// ResizeWidget says the window shows the widget key at cols by rows character cells from now on.
func (a *App) ResizeWidget(key string, cols, rows int) {
	if run := a.run(key); run != nil && cols > 0 && rows > 0 {
		_ = run.Resize(cols, rows)
	}
}

// PressWidget sends the widget key a key the user pressed, or text the user pasted.
func (a *App) PressWidget(key string, pressed *protocolv1.Key) {
	if run := a.run(key); run != nil {
		_ = run.Press(pressed)
	}
}

// CloseWidget closes the widget key and cancels any in-flight open for it.
func (a *App) CloseWidget(key string) {
	a.shows.mu.Lock()
	if a.shows.gen == nil {
		a.shows.gen = map[string]uint64{}
	}
	a.shows.gen[key]++
	cancel := a.shows.cancels[key]
	delete(a.shows.cancels, key)
	run := a.shows.runs[key]
	delete(a.shows.runs, key)
	a.shows.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if run != nil {
		run.Close()
	}
	a.drop(key)
}

// closeWidgets closes every open widget and cancels every in-flight widget open.
func (a *App) closeWidgets() {
	a.shows.mu.Lock()
	a.shows.closed = true
	cancels := a.shows.cancels
	runs := a.shows.runs
	a.shows.cancels = nil
	a.shows.runs = nil
	a.shows.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	for _, run := range runs {
		run.Close()
	}
}
