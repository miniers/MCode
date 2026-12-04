package mcodeui

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type stewardDecisionOption struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

type stewardDecision struct {
	ID          string                  `json:"id"`
	Task        string                  `json:"task"`
	TaskID      string                  `json:"task_id"`
	Thread      string                  `json:"thread"`
	Question    string                  `json:"question"`
	Options     []stewardDecisionOption `json:"options"`
	Recommended string                  `json:"recommended"`
}

type stewardDecisionAnswer struct {
	ID     string `json:"id"`
	Answer string `json:"answer"`
	By     string `json:"by"`
}

func parseStewardDecision(text string) (stewardDecision, bool) {
	var decision stewardDecision
	err := json.Unmarshal([]byte(text), &decision)
	return decision, err == nil && decision.ID != "" && decision.Question != ""
}

// 最后一条同编号回答代表当前状态，允许后端追加改答记录。
func stewardDecisionResult(decision stewardDecision, messages []Message) (text string, remote bool, answered bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Kind != stewardDecisionAnswerKind || (m.Role != "user" && m.Role != "system") {
			continue
		}
		var answer stewardDecisionAnswer
		if json.Unmarshal([]byte(m.Text), &answer) != nil || answer.ID != decision.ID {
			continue
		}
		remote = answer.By == "remote"
		if answer.Answer == "忽略" {
			return locale.T("tlStewardDecisionIgnored"), remote, true
		}
		for _, option := range decision.Options {
			if option.Key == answer.Answer {
				return locale.T("tlStewardDecisionChosenOption", "key", answer.Answer, "text", option.Text), remote, true
			}
		}
		return locale.T("tlStewardDecisionChosen", "key", answer.Answer), remote, true
	}
	return "", false, false
}

func stewardDecisionShortcut(key ui.Key, options []stewardDecisionOption) (string, bool) {
	if key < ui.Key1 || key > ui.Key9 {
		return "", false
	}
	index := int(key - ui.Key1)
	if index >= len(options) {
		return "", false
	}
	return options[index].Key, true
}

func stewardDecisionMessage(id, answer string) string { return id + " " + answer }

const stewardDecisionSubmitting = "\x00submitting"

func (s *chatState) answerStewardDecision(id, answer string) {
	client, ok := s.client.(stewardDecisionAnswerClient)
	if !ok {
		s.sendTextOnly(stewardDecisionMessage(id, answer))
		return
	}
	st := getStewardOpenState(s)
	st.mu.Lock()
	if st.decisionErrors == nil {
		st.decisionErrors = make(map[string]string)
	}
	if strings.HasPrefix(st.decisionErrors[id], stewardDecisionSubmitting) {
		st.mu.Unlock()
		return
	}
	st.decisionErrors[id] = stewardDecisionSubmitting + answer
	st.mu.Unlock()
	s.invalidate()
	go func() {
		err := client.AnswerStewardDecision(context.Background(), id, answer)
		st.mu.Lock()
		if err != nil {
			st.decisionErrors[id] = err.Error()
		} else {
			delete(st.decisionErrors, id)
		}
		st.mu.Unlock()
		s.invalidate()
	}()
}

// stewardDecisionDraft 把决策编号前缀加到草稿前面：草稿为空时只留前缀，
// 已带同一前缀时不重复添加，并保留用户原有内容。
func stewardDecisionDraft(draft, id string) string {
	prefix := id + " "
	trimmed := strings.TrimSpace(draft)
	if trimmed == "" {
		return prefix
	}
	if strings.HasPrefix(trimmed, prefix) || trimmed == id {
		return draft
	}
	return prefix + draft
}

func lastInteractiveStewardDecision(messages []Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Kind != stewardDecisionKind {
			continue
		}
		decision, ok := parseStewardDecision(m.Text)
		if !ok {
			continue
		}
		if _, _, answered := stewardDecisionResult(decision, messages); !answered {
			return m.ID
		}
	}
	return ""
}

type stewardDecisionCachedResult struct {
	text     string
	remote   bool
	answered bool
}

var stewardDecisionResultBuildCount atomic.Int64

func (s *chatState) stewardDecisionState(decision stewardDecision) (res stewardDecisionCachedResult, lastInteractiveID string, draftEmpty bool) {
	if s == nil {
		return stewardDecisionCachedResult{}, "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	draftEmpty = strings.TrimSpace(s.draft) == ""
	if !s.stewardDecisionValid || s.stewardDecisionRev != s.messagesRev {
		s.stewardDecisionRev = s.messagesRev
		s.stewardDecisionValid = true
		s.stewardDecisionResults = nil
		s.stewardDecisionLastID = ""
		s.stewardDecisionLastIDValid = false
	}
	if s.stewardDecisionResults == nil {
		s.stewardDecisionResults = make(map[string]stewardDecisionCachedResult)
	}
	var ok bool
	res, ok = s.stewardDecisionResults[decision.ID]
	if !ok {
		text, remote, answered := stewardDecisionResult(decision, s.messages)
		res = stewardDecisionCachedResult{text: text, remote: remote, answered: answered}
		s.stewardDecisionResults[decision.ID] = res
		stewardDecisionResultBuildCount.Add(1)
	}
	if !res.answered && draftEmpty {
		if !s.stewardDecisionLastIDValid {
			s.stewardDecisionLastID = lastInteractiveStewardDecision(s.messages)
			s.stewardDecisionLastIDValid = true
		}
		lastInteractiveID = s.stewardDecisionLastID
	}
	return res, lastInteractiveID, draftEmpty
}

func renderStewardDecisionCard(s *chatState, m Message) ui.Element {
	c := ui.Current()
	decision, ok := parseStewardDecision(m.Text)
	if !ok {
		return renderStewardReply(s, m)
	}
	res, lastInteractiveID, draftEmpty := s.stewardDecisionState(decision)
	result, remote, answered := res.text, res.remote, res.answered
	st := getStewardOpenState(s)
	st.mu.Lock()
	answerError := st.decisionErrors[decision.ID]
	st.mu.Unlock()
	submitting := strings.HasPrefix(answerError, stewardDecisionSubmitting)
	selected := strings.TrimPrefix(answerError, stewardDecisionSubmitting)
	if submitting {
		answerError = ""
	}
	if !answered && !submitting && draftEmpty && lastInteractiveID == m.ID {
		for key := ui.Key1; key <= ui.Key9; key++ {
			// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
			if answer, valid := stewardDecisionShortcut(key, decision.Options); valid && c.Shortcut(0, key) {
				s.answerStewardDecision(decision.ID, answer)
			}
		}
	}

	accent := ThemeAccent()
	card := ui.Column().Key("steward-decision-" + m.ID).Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(
		timelineContentMaxWidth(s)), AlignSelf: style.Center, Radius: RadiusLG, Background: accent.Alpha(0.06).Over(ThemeSurface()), Padding: style.Pad(

		Space5), Gap: Space3})
	target := float32(0)
	if answered {
		target = 1
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	state := card.AnimateTo("answered", target, ui.Animation{Duration: animateDuration(DurFast)})
	// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	card.Border(Hairline, accent.Alpha(0.25).Mix(ThemeBorder(), state))
	return card.Children(func() {
		ui.Row().Key("steward-decision-title-" + m.ID).Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
			ui.Text(decision.ID).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeSecondaryText()})
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(decision.Question).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if decision.Task != "" {
				if decision.TaskID != "" {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					btn := ui.ButtonBase().Key("steward-decision-task-" + m.ID).Label(decision.Task).Style(ui.Style{Radius: RadiusSM, MinWidth: style.Px(0)}).Shrink(1).
						OnClick(func() {
							openStewardTaskDetail(s, KanbanTask{ID: decision.TaskID, Title: decision.Task, ThreadID: decision.Thread})
						})
					focusRing(btn)
					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					btn.Scale(scale, scale)
					color := ThemeSecondaryText()
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if btn.Hovered() {
						color = ThemePrimaryText()
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						btn.Background(ThemeHover())
					}
					btn.Children(func() {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						taskText := ui.Text(decision.Task).Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: color, MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
						if taskText.Truncated() {
							taskText.Tooltip(decision.Task)
						}
					})
				} else {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(decision.Task).Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
				}
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if answered {
			ui.Row().Key("steward-decision-result-" + m.ID).Style(ui.Style{Gap: Space2, Align: style.Center}).Children(func() {
				ui.Text(result).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeSecondaryText()})
				if remote {
					ui.Icon(IconSmartphone()).Style(ui.Style{Width: 12, Height: 12, TextColor: ThemeSecondaryText()}).Tooltip(locale.T("tlStewardDecisionRemoteTooltip"))
				}
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if answerError != "" {
			ui.Text(answerError).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeDanger(), Width: style.Fill})
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, option := range decision.Options {
			option := option
			label := option.Key + " " + option.Text
			btn := ui.ButtonBase().Key("steward-decision-option-" + m.ID + "-" + option.Key).
				Label(label).Disabled(submitting).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, Space3), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeBorder()}).OnClick(func() {
				s.answerStewardDecision(decision.ID, option.Key)
			})
			focusRing(btn)
			pressed := float32(0)
			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			if !submitting && btn.Pressed() {
				pressed = 1
			}
			press := btn.AnimateTo("press", pressed, ui.Animation{Duration: animateDuration(DurFast)})
			bg := ThemeSurface()
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if !submitting && btn.Hovered() {
				bg = ThemeHover()
			}
			fg := ThemePrimaryText()
			if submitting {
				fg = ThemeTertiaryText()
			}
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(bg.Mix(ThemeHover(), press)).Children(func() {
				ui.Row().Key("steward-decision-option-row-" + m.ID + "-" + option.Key).Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(label).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: fg, Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
					if submitting && option.Key == selected {
						LoadingIndicator(nil, "", IconSM)
					} else if option.Key == decision.Recommended {
						renderRecommendedBadge("steward-decision-recommended-" + m.ID + "-" + option.Key)
					}
				})
			})
		}
		ui.Row().Key("steward-decision-actions-" + m.ID).Style(ui.Style{Gap: Space2}).Children(func() {
			Button(ButtonProps{Key: "steward-decision-ignore-" + m.ID, Text: locale.T("tlStewardDecisionIgnore"), Disabled: submitting, Loading: submitting && selected == "忽略", Variant: ButtonSecondary, Size: ControlMD, OnClick: func() {
				s.answerStewardDecision(decision.ID, "忽略")
			}})
			Button(ButtonProps{Key: "steward-decision-other-" + m.ID, Text: locale.T("tlStewardDecisionOther"), Disabled: submitting, Variant: ButtonSecondary, Size: ControlMD, OnClick: func() {
				s.mu.Lock()
				s.draft = stewardDecisionDraft(s.draft, decision.ID)
				s.composerFocusRequest = true
				s.completionCaretToEnd = true
				s.mu.Unlock()
				s.invalidate()
			}})
		})
	})
}
