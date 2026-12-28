package platform

import (
	"cmp"
	"slices"

	"github.com/MehmetMHY/ch/pkg/types"
)

// SessionCharges snapshots the active session independently of verbose run totals.
func (m *Manager) SessionCharges() []types.SessionCharge {
	if m == nil || m.verbose == nil {
		return nil
	}
	m.verbose.mu.Lock()
	defer m.verbose.mu.Unlock()
	return slices.Clone(m.verbose.charges)
}

func (m *Manager) RestoreSessionCharges(session *types.SessionFile) {
	if m == nil || m.verbose == nil {
		return
	}
	charges := slices.Clone(session.Charges)
	if charges == nil {
		charges = legacyCharges(session)
	}
	m.verbose.mu.Lock()
	m.verbose.charges = charges
	m.verbose.mu.Unlock()
}

// Older files have no usage data. Count each message once, carrying its
// framing and text into every subsequent request until compression.
func legacyCharges(session *types.SessionFile) []types.SessionCharge {
	summaries := make(map[int]string)
	for _, c := range session.Compressions {
		summaries[c.ThroughIndex] = c.Summary
	}
	var charges []types.SessionCharge
	var system, input int64
	input = 3 // Assistant reply framing.
	for i, entry := range session.ChatHistory {
		text := cmp.Or(entry.Context, entry.User)
		if entry.Context != "" && entry.Bot != "" {
			text += "\n\n" + entry.User
		}
		if text != "" || len(entry.ImageIDs) > 0 || i == 0 {
			input += 4 + estimateStatsTokens(text)
		}
		if i == 0 {
			system = input
		}
		if entry.Bot != "" {
			platform := cmp.Or(entry.Platform, session.Platform)
			output := estimateStatsTokens(entry.Bot)
			charge := types.SessionCharge{Platform: platform, Model: cmp.Or(entry.Model, session.Model), Input: input, Output: output}
			if platform == session.Platform && localOllama(platform, session.BaseURL) {
				charge = types.SessionCharge{USD: new(float64)}
			}
			charges = append(charges, charge)
			input += 4 + output
		}
		if summary, ok := summaries[i]; ok {
			input = system + 4 + estimateStatsTokens("Compressed conversation summary:\n\n"+summary)
		}
	}
	return charges
}

// SessionCostSummary retries unpriced usage against the existing catalog only.
func (m *Manager) SessionCostSummary() string {
	if m == nil || m.verbose == nil {
		return "unknown"
	}
	var catalog ModelsDevCatalog
	loaded := false
	var total runTotals
	for _, charge := range m.SessionCharges() {
		total.requests++
		if charge.USD == nil && charge.Platform != "" && charge.Model != "" && charge.Input > 0 && charge.Output >= 0 {
			if !loaded {
				cfg := *m.config
				cfg.ModelsDevEnabled = false
				catalog = getModelsDevClient().catalogForConfig(&cfg)
				loaded = true
			}
			charge.USD = m.catalogCost(catalog, &requestStats{
				platform: charge.Platform, model: charge.Model, input: &charge.Input, output: &charge.Output,
				cached: charge.Cached, cacheWrite: charge.CacheWrite, reasoning: charge.Reasoning,
			})
			charge.Estimated = true
		}
		if validStatsPrice(charge.USD) {
			total.priced++
			total.cost += *charge.USD
			total.costEstimated = total.costEstimated || charge.Estimated
		}
	}
	if total.priced < total.requests && total.cost == 0 {
		return "unknown"
	}
	return total.costSummary()
}
