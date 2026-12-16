package main

type monthTotal struct {
	Month    string  `json:"month"`
	Currency string  `json:"currency"`
	In       float64 `json:"in"`
	Out      float64 `json:"out"`
}

// monthlyTotals keeps the order of the transactions (newest first).
func monthlyTotals(ops []operation) []monthTotal {
	out := []monthTotal{}
	index := map[[2]string]int{}
	for _, o := range ops {
		key := [2]string{o.date[:min(7, len(o.date))], o.currency}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, monthTotal{Month: key[0], Currency: key[1]})
		}
		if o.amount < 0 {
			out[i].Out += o.amount
		} else {
			out[i].In += o.amount
		}
	}
	return out
}
