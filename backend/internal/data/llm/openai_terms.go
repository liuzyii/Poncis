package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"poncis/backend/internal/biz/automation"
)

const termExtractionPrompt = `# 任务

从提供的漫画文本中提取新术语，为既有的术语表补充新的术语。

# 输入

- pairs[]：按阅读顺序排列的原文（raw）、译文（translation）、校对文（proof）。
- existing.terms[]：漫画既有的术语表，字段为 raw（原文）、translation（翻译）、tip（简要说明）、type（类型）；为空时，表示无既有术语表，你需要为空术语表补充术语。
- context_terms[]：一些尚未加入术语表，待批准的候选术语，仅用于去重。
- source_language、target_language：源语言、目标语言。

# 规则

1. 术语的译文和说明，按照目标语言给出。
2. 通读全部漫画内容后提取；提取作品统一译名的稳定人物、地点、组织、作品、物品、能力、事件等专有概念；需要从译者的视角出发，排除普通词、问候、章节标题、作者名、临时玩笑、日常动作等。
3. raw 必须是原文中实际出现的完整子串；每个实体只取一个常用完整写法，不造别名。
4. 选译名时优先 proof，其次 translation。
5. 若新术语无可用译名，依据语义、作品背景和语言风格，给出译文。
6. 从原文语义出发，与 existing.terms 和 context_terms 中既有术语接近的，全部排除，包括别名、简称、敬称、写法变体等。
7. tip 用目标语言写一句身份、关系、定义等简洁说明信息；说明信息只能从给出的漫画内容总结。
8. type 使用：1 人物、2 地点、3 时间、4 物品、5 技能、6 事件、999 其他或不确定。

# 输出

只返回符合指定 JSON Schema 的 JSON 对象，不得做任何额外的说明或代码围栏。

# 输出示例

{"terms":[{"raw":"東京","translation":"东京","tip":"地名","type":2}]}`

// ExtractTerms sends the complete saved chapter and glossary for one extraction and deduplication pass.
func (c *OpenAIClient) ExtractTerms(ctx context.Context, in automation.TermExtractionInput) ([]automation.ProposedTerm, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model, PromptVersion: "term-extraction-v13"}
	// Keep workflow identities out of the model reference; only text and glossary facts are needed.
	type pair struct {
		Raw         string `json:"raw"`
		Translation string `json:"translation"`
		Proof       string `json:"proof"`
	}
	type term struct {
		Raw         string `json:"raw"`
		Translation string `json:"translation"`
		Tip         string `json:"tip"`
		Type        int    `json:"type"`
	}
	reference := struct {
		SourceLanguage string `json:"source_language"`
		TargetLanguage string `json:"target_language"`
		Pairs          []pair `json:"pairs"`
		Existing       struct {
			Terms []term `json:"terms"`
		} `json:"existing"`
		ContextTerms []term `json:"context_terms"`
	}{SourceLanguage: in.SourceLanguage, TargetLanguage: in.TargetLanguage, Pairs: make([]pair, 0, len(in.Pairs))}
	reference.Existing.Terms = make([]term, 0, len(in.Existing.Terms))
	reference.ContextTerms = make([]term, 0, len(in.ContextTerms))
	for _, entry := range in.Pairs {
		reference.Pairs = append(reference.Pairs, pair{Raw: entry.Source, Translation: entry.Target, Proof: entry.Proof})
	}
	for _, value := range in.Existing.Terms {
		reference.Existing.Terms = append(reference.Existing.Terms, term{Raw: value.Source, Translation: value.Target, Tip: value.Tip, Type: value.Type})
	}
	for _, value := range in.ContextTerms {
		reference.ContextTerms = append(reference.ContextTerms, term{Raw: value.Source, Translation: value.Target, Tip: value.Tip, Type: value.Type})
	}
	input, err := json.Marshal(reference)
	if err != nil {
		return nil, meta, err
	}
	var result struct {
		Terms *[]struct {
			Raw         string `json:"raw"`
			Translation string `json:"translation"`
			Tip         string `json:"tip"`
			Type        int    `json:"type"`
		} `json:"terms"`
	}
	meta, err = c.completeJSON(ctx, completionSpec{prompt: termExtractionPrompt, version: meta.PromptVersion, outputSchema: termOutputSchema()}, string(input), &result)
	if err != nil {
		return nil, meta, err
	}
	if result.Terms == nil {
		return nil, meta, fmt.Errorf("%w: terms array required", automation.ErrInvalidModelOutput)
	}
	terms := make([]automation.ProposedTerm, 0, len(*result.Terms))
	for _, value := range *result.Terms {
		terms = append(terms, automation.ProposedTerm{Source: value.Raw, Target: value.Translation, Tip: value.Tip, Type: value.Type})
	}
	return terms, meta, nil
}
