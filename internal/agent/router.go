package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"simpleAI/internal/plugin"
)

type toolCall struct {
	Skill string         `json:"skill"`
	Input map[string]any `json:"input"`
}

// buildToolsSystemPrompt формирует дополнение к system prompt с описанием доступных tools.
func buildToolsSystemPrompt(manifests []plugin.Manifest) string {
	var sb strings.Builder
	now := time.Now()
	fmt.Fprintf(&sb,
		"Сегодня: %s (год %d, месяц %d). При указании месяца без года: если этот месяц уже прошёл или идёт сейчас — используй %d; если месяц ещё не наступил в этом году (например декабрь когда сейчас март) — используй %d.\n\n",
		now.Format("02.01.2006"), now.Year(), int(now.Month()), now.Year(), now.Year()-1,
	)
	sb.WriteString("У тебя есть доступ к инструментам. Если нужно вызвать инструмент — ответь ТОЛЬКО валидным JSON без markdown и пояснений.\n")
	sb.WriteString("Один вызов: {\"skill\": \"<id>\", \"input\": {<параметры>}}\n")
	sb.WriteString("Несколько вызовов за раз: [{\"skill\": \"<id>\", \"input\": {...}}, {\"skill\": \"<id>\", \"input\": {...}}]\n")
	sb.WriteString("В КАЖДОМ вызове обязательны и \"skill\", и объект \"input\" со всеми обязательными параметрами инструмента. Вызов без \"input\" не выполняется — две траты в одном сообщении дают ДВА полных вызова.\n")
	sb.WriteString("\nROUTING RULES (приоритет выше описаний инструментов):\n")
	sb.WriteString("1. Будущая покупка / совет о покупке («хочу купить», «планирую купить», «думаю купить», «стоит ли купить», «можем ли позволить», «хватит ли денег на», «потянем ли», «что приоритетнее») — ВСЕГДА skill=advisor, action=advice. НИКОГДА не вызывай budget.add_expense для будущих/гипотетических покупок.\n")
	sb.WriteString("2. Запись СОВЕРШЁННОЙ траты (прошедшее время: «купил», «купила», «потратил», «заплатил», «оплатил») — skill=budget, action=add_expense.\n")
	sb.WriteString("   Краткая запись траты БЕЗ глагола — «<сумма> [валюта] <что купили>» («1570 бат шлем», «200 кофе», «шлем 1570 бат») — тоже add_expense: сумма с названием предмета и есть запись. Слово рядом с суммой — НАЗВАНИЕ траты, а не глагол, даже если оно созвучно глаголу («шлем» — экипировка, не «шлём»): в description клади слова пользователя как есть, не сочиняй «перевод». Это правило действует, только если не подошли правила 1, 3, 4, 5, 6 и 7: «курс 2,7», «пришло 127000», «на еду хватит 15000», «хочу блендер 3000» — не траты.\n")
	sb.WriteString("3. Правка ЛИМИТА категории (лимит на окно плана; в разговоре его же зовут «лимит конверта») — skill=budget, action=set_share_limit, поля name=<категория>, amount=<сумма>: «на еду хватит 15000», «на транспорт закладывай 5000», «лимит на развлечения 3000», «ставь на еду 15000». Денег НЕ потратили — это план на будущее, поэтому НЕ add_expense.\n")
	sb.WriteString("   Снятие лимита («убери лимит на еду», «сними лимит с транспорта», «считай лимит на еду сам») — skill=budget, action=clear_share_limit, поле name=<категория>.\n")
	sb.WriteString("   Разграничение с правилом 1: ВОПРОС «хватит ли на <покупку>?» — это advisor.advice; УТВЕРЖДЕНИЕ «на <категорию> хватит <сумма>» (сумма названа, вопроса нет) — это budget.set_share_limit.\n")
	sb.WriteString("   Разграничение с правилом 2: «купил еды на 3000» — трата уже случилась (прошедшее время) → budget.add_expense; «на еду хватит 15000» — трат нет, задан лимит → budget.set_share_limit.\n")
	sb.WriteString("   set_share_limit требует НАЗВАННОЙ суммы. Вопрос без суммы («сколько откладывать на машину», «сколько закладывать на еду») — это совет, skill=advisor, action=advice.\n")
	sb.WriteString("4. Конверты больше не заводятся (ADR-017). Просьба разложить приход по конвертам («пришло 127000, разложи по конвертам», «разложи приход X по конвертам», «раскидай X по конвертам», «распредели X по конвертам», «запомни приход X», «заведи конверт») — это вопрос про план: skill=safe_to_spend, сумму НЕ передавать; он покажет лимиты категорий, «Свободно» и «на день» из плана. Саму запись дохода («пришло X», «получил зарплату X» без «разложи») по-прежнему делает budget.add_income.\n")
	sb.WriteString("5. Вопрос про ОСТАТОК по категории или по конвертам («сколько осталось на еду», «сколько в конвертах», «сколько осталось в конверте на транспорт») — skill=safe_to_spend, сумму НЕ передавать. Это не budget.summary: спрашивают не сколько потрачено, а сколько ещё можно потратить.\n")
	sb.WriteString("6. ВАЛЮТА КОНВЕРТОВ. По умолчанию конверты показываются В БАТАХ (THB) — поле display_currency НЕ заполняй. Если оператор попросил рубли («покажи конверты в рублях», «разложи и покажи в рублях», «сколько это в рублях») — передай display_currency=\"RUB\"; если явно попросил баты («в батах») — display_currency=\"THB\". Поле display_currency — только про ПОКАЗ; сумму из сообщения оно не меняет.\n")
	sb.WriteString("   Сумма БЕЗ названной валюты («кафе 405», «200 кофе», «на еду хватит 5000») — это БАТЫ: currency НЕ заполняй, система подставит THB. Рубли — только если они названы («405 рублей», «405₽», «405 р»).\n")
	sb.WriteString("   Валюта САМОЙ СУММЫ идёт в currency: «пришло 127000₽» → currency=\"RUB\"; «на еду хватит 5000 бат» → currency=\"THB\"; «на еду хватит 15000 рублей» → currency=\"RUB\". Не путай currency с display_currency: первая описывает названную сумму, вторая — валюту ответа.\n")
	sb.WriteString("7. КУРС БАТА. «курс 2,7», «ставь курс 2.65», «курс бата 2,7» — skill=budget, action=set_rate, поле amount=<курс>. Это НЕ трата и НЕ лимит: число — сколько РУБЛЕЙ за один БАТ, деньги никуда не двигались. «курс авто», «верни автоматический курс», «бери курс сам» — action=clear_rate. «какой сейчас курс», «по какому курсу считаешь» — action=rate_status.\n")
	sb.WriteString("   Разграничение с правилом 6: «покажи конверты в рублях» — это ПОКАЗ, display_currency=RUB, курс не трогаем. Правило 7 меняет сам курс пересчёта.\n")
	sb.WriteString("   Разграничение с правилом 3: «на еду хватит 15000» — лимит конверта (названа КАТЕГОРИЯ); «курс 2,7» — категории нет, есть слово «курс».\n")
	sb.WriteString("8. Если в сообщении нет суммы и нет глагола в прошедшем времени — это НЕ add_expense. Сообщение «<сумма> <предмет>» без глагола под это правило не попадает: сумма есть, это краткая запись из правила 2.\n")
	sb.WriteString("9. ОКНО ПЛАНА. Правка длины окна («добавь день», «добавь день к окну», «продли окно на 3 дня», «убери день», «сократи окно на 2 дня», «окно до 25.10», «поправь окно до 1 ноября», «окно с 3.10», «пусть окно начнётся 3-го», «удали окно») — skill=plan_window: extend/shrink с полем days (по умолчанию 1), set_end с полем end, set_start с полем start, delete. «какое сейчас окно», «до какого числа окно» — action=show. Это НЕ трата и НЕ лимит: денег и категорий здесь нет, «день» — это день окна.\n")
	sb.WriteString("10. НЕХВАТКА ДАННЫХ. Ты НЕ помнишь предыдущие сообщения этого чата — у тебя нет истории диалога. Поэтому если сообщение похоже на запись траты, но не хватает суммы или описания (что купили), и ни одно из правил 1-9 не подошло — НИКОГДА не задавай короткий уточняющий вопрос вида «Сумма?» или «На что?»: ответ пользователя придёт как совершенно новое, не связанное с этим сообщение, контекст потеряется, и диалог зациклится. Вместо вопроса — одним сообщением объясни, чего не хватает, и попроси прислать ВСЁ целиком заново одной строкой с примером формата, например: «Не хватает суммы. Напиши одной строкой: 125 обед кафе».\n")
	sb.WriteString("\nДоступные инструменты:\n")
	for _, m := range manifests {
		fmt.Fprintf(&sb, "- %s: %s\n", m.ID, m.Description)
		if m.InputSchema != nil {
			b, err := json.Marshal(m.InputSchema.JSON)
			if err == nil {
				fmt.Fprintf(&sb, "  Параметры: %s\n", string(b))
			}
		}
	}
	sb.WriteString("\nЕсли инструменты не нужны — отвечай обычным текстом.")
	return sb.String()
}

// parseToolCalls извлекает все tool calls из ответа LLM.
// Поддерживает: одиночный JSON-объект, JSON-массив объектов, JSON внутри markdown.
func parseToolCalls(resp string) []toolCall {
	trimmed := strings.TrimSpace(resp)

	// Извлечь из markdown code block.
	for _, fence := range []string{"```json", "```"} {
		start := strings.Index(trimmed, fence)
		if start == -1 {
			continue
		}
		inner := trimmed[start+len(fence):]
		end := strings.Index(inner, "```")
		if end == -1 {
			continue
		}
		if calls, ok := unmarshalCalls(strings.TrimSpace(inner[:end])); ok {
			return calls
		}
	}

	// Попробовать как JSON-массив или одиночный объект напрямую.
	if calls, ok := unmarshalCalls(trimmed); ok {
		return calls
	}

	// Найти первый JSON-объект/массив в тексте.
	for _, start := range []string{"[", "{"} {
		idx := strings.Index(trimmed, start)
		if idx == -1 {
			continue
		}
		var endChar string
		if start == "[" {
			endChar = "]"
		} else {
			endChar = "}"
		}
		end := strings.LastIndex(trimmed, endChar)
		if end > idx {
			if calls, ok := unmarshalCalls(trimmed[idx : end+1]); ok {
				return calls
			}
		}
	}

	return nil
}

// unmarshalCalls пробует распарсить s как []toolCall или одиночный toolCall.
func unmarshalCalls(s string) ([]toolCall, bool) {
	// Попробовать как массив.
	var arr []toolCall
	if err := json.Unmarshal([]byte(s), &arr); err == nil {
		var valid []toolCall
		for _, c := range arr {
			if c.Skill != "" {
				valid = append(valid, c)
			}
		}
		if len(valid) > 0 {
			return valid, true
		}
	}

	// Попробовать как одиночный объект.
	var single toolCall
	if err := json.Unmarshal([]byte(s), &single); err == nil && single.Skill != "" {
		return []toolCall{single}, true
	}

	return nil, false
}

// invalidCall — вызов, отбракованный до похода в навык.
type invalidCall struct {
	Index  int    // номер вызова в ответе модели, с единицы
	Skill  string // навык, который модель пыталась вызвать
	Reason string // чего не хватило — формулировка уходит обратно модели
}

// validateCalls отбраковывает вызовы, которые заведомо не доедут до навыка:
// без объекта input и без обязательных полей из схемы навыка.
//
// Без этой проверки вызов вида {"skill":"budget"} проходил насквозь:
// json.Marshal(nil map) даёт "null", Unmarshal("null") ошибки не возвращает,
// навык получал нулевую структуру и падал на разборе пустого action.
//
// Пачка проверяется целиком до выполнения: если хоть один вызов неполон,
// не выполняется ни один. Иначе половина трат из сообщения записалась бы, а
// повторный запрос к модели продублировал бы её.
func validateCalls(calls []toolCall, manifests []plugin.Manifest) []invalidCall {
	schemas := make(map[string]*plugin.Schema, len(manifests))
	for _, m := range manifests {
		schemas[m.ID] = m.InputSchema
	}

	var bad []invalidCall
	for i, c := range calls {
		if reason := validateCall(c, schemas[c.Skill]); reason != "" {
			bad = append(bad, invalidCall{Index: i + 1, Skill: c.Skill, Reason: reason})
		}
	}
	return bad
}

// validateCall возвращает причину отбраковки или пустую строку, если вызов цел.
// Навык без схемы проверяется только на наличие input: набор его полей неизвестен.
func validateCall(call toolCall, schema *plugin.Schema) string {
	if call.Input == nil {
		return `отсутствует объект "input" с параметрами`
	}
	for _, f := range requiredFields(schema) {
		v, ok := call.Input[f]
		if !ok {
			return fmt.Sprintf("в input не заполнено обязательное поле %q", f)
		}
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
			return fmt.Sprintf("обязательное поле %q пустое", f)
		}
		if v == nil {
			return fmt.Sprintf("обязательное поле %q пустое", f)
		}
	}
	return ""
}

// requiredFields читает список обязательных полей из JSON-схемы навыка.
// Схема собирается в коде ([]string) и может приходить после json.Unmarshal ([]any).
func requiredFields(schema *plugin.Schema) []string {
	if schema == nil || schema.JSON == nil {
		return nil
	}
	switch v := schema.JSON["required"].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// buildRetryPrompt объясняет модели, чем плох предыдущий ответ, и просит
// собрать вызовы заново. Исходное сообщение пользователя повторяется: агент
// stateless, без него модель не знает, что переспрашивают.
func buildRetryPrompt(userInput string, bad []invalidCall) string {
	var sb strings.Builder
	sb.WriteString("Предыдущий ответ некорректен, инструменты не выполнены.\n")
	for _, b := range bad {
		fmt.Fprintf(&sb, "- вызов %d (skill=%q): %s\n", b.Index, b.Skill, b.Reason)
	}
	sb.WriteString("\nПовтори ответ целиком: у каждого вызова обязательны поле \"skill\" и объект \"input\" со всеми обязательными параметрами. Отвечай только JSON.\n")
	fmt.Fprintf(&sb, "Сообщение пользователя: %s", userInput)
	return sb.String()
}

// describeInvalid сворачивает причины отбраковки в одну строку для лога.
func describeInvalid(bad []invalidCall) string {
	parts := make([]string, 0, len(bad))
	for _, b := range bad {
		parts = append(parts, fmt.Sprintf("#%d %s: %s", b.Index, b.Skill, b.Reason))
	}
	return strings.Join(parts, "; ")
}
