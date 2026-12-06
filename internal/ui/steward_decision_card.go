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

const stewardDecisionRemoteIconSize float32 = 12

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
	s.invalidateStewardDecisions()
	go func() {
		err := client.AnswerStewardDecision(context.Background(), id, answer)
		st.mu.Lock()
		if err != nil {
			st.decisionErrors[id] = err.Error()
		} else {
			delete(st.decisionErrors, id)
		}
		st.mu.Unlock()
		s.invalidateStewardDecisions()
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
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	decision, ok := parseStewardDecision(m.Text)
	if !ok {
		return renderStewardReply(s, m)
	}
	st := getStewardOpenState(s)
	readState := func() (res stewardDecisionCachedResult, lastInteractiveID string, draftEmpty bool, submitting bool, selected string, answerError string) {
		if s != nil {
			_ = stewardStateSignal(s).Get()
			_ = s.timelineSignal().Get().messagesRev
			_ = s.composerInputSignal().Get().draft
		}
		res, lastInteractiveID, draftEmpty = s.stewardDecisionState(decision)
		st.mu.Lock()
		rawErr := st.decisionErrors[decision.ID]
		st.mu.Unlock()
		submitting = strings.HasPrefix(rawErr, stewardDecisionSubmitting)
		selected = strings.TrimPrefix(rawErr, stewardDecisionSubmitting)
		if !submitting {
			answerError = rawErr
		}
		return
	}
	ui.Show(func() bool {
		res, lastInteractiveID, draftEmpty, submitting, _, _ := readState()
		return !res.answered && !submitting && draftEmpty && lastInteractiveID == m.ID
	}, func() {
		for key := ui.Key1; key <= ui.Key9; key++ {
			key := key
			if answer, valid := stewardDecisionShortcut(key, decision.Options); valid {
				ui.Shortcut(0, key, func() {
					res, lastInteractiveID, draftEmpty := s.stewardDecisionState(decision)
					st.mu.Lock()
					rawErr := st.decisionErrors[decision.ID]
					st.mu.Unlock()
					submitting := strings.HasPrefix(rawErr, stewardDecisionSubmitting)
					if !res.answered && !submitting && draftEmpty && lastInteractiveID == m.ID {
						s.answerStewardDecision(decision.ID, answer)
					}
				})
			}
		}
	})

	answeredBorder := motionAnimateTo(func() float32 {
		res, _, _, _, _, _ := readState()
		if res.answered {
			return 1
		}
		return 0
	}, DurFast, EaseOut)

	card := ui.Column().Key("steward-decision-" + m.ID).Style(style.Dynamic(func() style.Attr {
		accent := ThemeAccent()
		return style.Of(
			style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.AlignSelf(style.Center),
			style.Radius(RadiusLG), style.Background(buttonOverlay(ThemeSurface(), accent.Alpha(0.06))),
			style.Padding(Space5), style.Gap(Space3),
			style.BorderWidth(Hairline), style.BorderColor(accent.Alpha(0.25).Mix(ThemeBorder(), answeredBorder.Get())),
		)
	}))
	return card.Children(func() {
		ui.Row().Key("steward-decision-title-"+m.ID).Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
			ui.Text(decision.ID).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
			}))
			ui.Text(decision.Question).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
			}))
			if decision.Task != "" {
				if decision.TaskID != "" {
					hovered := ui.NewSignal(false)
					btn := ui.ButtonBase().Key("steward-decision-task-" + m.ID).Label(decision.Task).
						Style(style.Dynamic(func() style.Attr {
							st := style.Of(style.Radius(RadiusSM), style.MinWidth(0), style.Hover(style.Background(ThemeHover())))
							if !reduceMotion() {
								st = style.Of(st, motionStyle(buttonMotionStyle))
								st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
								st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
							}
							return st
						})).
						OnHover(func(in bool) { hovered.Set(in) }).
						OnClick(func() {
							openStewardTaskDetail(s, KanbanTask{ID: decision.TaskID, Title: decision.Task, ThreadID: decision.Thread})
						})
					focusRing(btn)
					btn.Children(func() {
						ui.Text(decision.Task).Style(style.Dynamic(func() style.Attr {
							color := ThemeSecondaryText()
							if hovered.Get() {
								color = ThemePrimaryText()
							}
							return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
						})).TooltipTruncated()
					})
				} else {
					ui.Text(decision.Task).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					}))
				}
			}
		})
		isAnswered := func() bool {
			res, _, _, _, _, _ := readState()
			return res.answered
		}
		ui.Show(isAnswered, func() {
			ui.Dynamic(func() {
				res, _, _, _, _, _ := readState()
				ui.Row().Key("steward-decision-result-"+m.ID).Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
					ui.Text(res.text).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
					}))
					if res.remote {
						ui.Icon(IconSmartphone()).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(stewardDecisionRemoteIconSize), style.Height(stewardDecisionRemoteIconSize), style.TextColor(ThemeSecondaryText()))
						})).Tooltip(locale.T("tlStewardDecisionRemoteTooltip"))
					}
				})
			})
		}, func() {
			ui.Show(func() bool {
				_, _, _, _, _, answerError := readState()
				return answerError != ""
			}, func() {
				ui.Text(func() string {
					_, _, _, _, _, answerError := readState()
					return answerError
				}).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemeDanger()), style.Width(style.Fill))
				}))
			})
			isSubmitting := func() bool {
				_, _, _, submitting, _, _ := readState()
				return submitting
			}
			for _, option := range decision.Options {
				option := option
				label := option.Key + " " + option.Text
				btn := ui.ButtonBase().Key("steward-decision-option-" + m.ID + "-" + option.Key).
					Label(label).Disabled(isSubmitting).
					Style(style.Dynamic(func() style.Attr {
						off := isSubmitting()
						fg := ThemePrimaryText()
						if off {
							fg = ThemeTertiaryText()
						}
						st := style.Of(
							style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM),
							style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
							style.Background(ThemeSurface()), style.TextColor(fg),
						)
						if !off {
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
							st = style.Of(st, style.Pressed(style.Background(ThemeHover())))
						}
						return style.Of(st, motionFeedback())
					})).
					OnClick(func() {
						s.answerStewardDecision(decision.ID, option.Key)
					})
				focusRing(btn)
				btn.Children(func() {
					ui.Row().Key("steward-decision-option-row-"+m.ID+"-"+option.Key).Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
						ui.Text(label).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(scaledFont(TypeBody)), style.Grow(1), style.MinWidth(0))
						}))
						ui.Dynamic(func() {
							_, _, _, submitting, selected, _ := readState()
							if submitting && option.Key == selected {
								LoadingIndicator(nil, "", IconSM)
							} else if option.Key == decision.Recommended {
								renderRecommendedBadge("steward-decision-recommended-" + m.ID + "-" + option.Key)
							}
						})
					})
				})
			}
			ui.Row().Key("steward-decision-actions-" + m.ID).Style(style.Gap(Space2)).Children(func() {
				Button(ButtonProps{
					Key:      "steward-decision-ignore-" + m.ID,
					Text:     locale.T("tlStewardDecisionIgnore"),
					Disabled: isSubmitting,
					Loading: func() bool {
						_, _, _, submitting, selected, _ := readState()
						return submitting && selected == "忽略"
					},
					Variant: ButtonSecondary,
					Size:    ControlMD,
					OnClick: func() {
						s.answerStewardDecision(decision.ID, "忽略")
					},
				})
				Button(ButtonProps{
					Key:      "steward-decision-other-" + m.ID,
					Text:     locale.T("tlStewardDecisionOther"),
					Disabled: isSubmitting,
					Variant:  ButtonSecondary,
					Size:     ControlMD,
					OnClick: func() {
						s.mu.Lock()
						s.draft = stewardDecisionDraft(s.draft, decision.ID)
						s.composerFocusRequest = true
						s.completionCaretToEnd = true
						s.mu.Unlock()
						s.publishComposerInput()
						invalidateStewardState(s)
					},
				})
			})
		})
	})
}
