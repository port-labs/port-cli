package factory

type Node interface{ queryNode() }

type Operand interface{ operand() }

type Text string

type List []string

type ContextRef struct {
	Context  string `json:"context"`
	Property string `json:"property"`
}

func (Text) operand()       {}
func (List) operand()       {}
func (ContextRef) operand() {}

type Rule struct {
	Property string  `json:"property"`
	Operator string  `json:"operator"`
	Value    Operand `json:"value"`
}

type Query struct {
	Combinator string `json:"combinator"`
	Rules      []Node `json:"rules"`
}

func (Rule) queryNode()  {}
func (Query) queryNode() {}

type Preset struct {
	Identifier string
	Title      string
	Query      Query
	Empty      string
}

// A zero Subject is the caller, through the search context like the web page.
type Subject struct {
	Identifier string
	Teams      []string
}

func (s Subject) user() Operand {
	if s.Identifier != "" {
		return Text(s.Identifier)
	}
	return ContextRef{Context: "user", Property: "$identifier"}
}

func (s Subject) teams() Operand {
	if s.Identifier != "" {
		if s.Teams == nil {
			return List{}
		}
		return List(s.Teams)
	}
	return ContextRef{Context: "userTeams", Property: "$identifier"}
}

func (s Subject) waitingOnUserRule() Rule {
	return Rule{Property: "waiting_on_user_ids", Operator: "contains", Value: s.user()}
}

func (s Subject) waitingForMeRules() []Node {
	return []Node{
		s.waitingOnUserRule(),
		Rule{Property: "waiting_on_team_ids", Operator: "containsAny", Value: s.teams()},
	}
}

func (s Subject) assigneeOrRequesterRules() []Node {
	return []Node{
		Rule{Property: "assignee_id", Operator: "=", Value: s.user()},
		Rule{Property: "requested_by_id", Operator: "=", Value: s.user()},
	}
}

func stateIn(states ...State) Rule {
	values := make(List, len(states))
	for i, state := range states {
		values[i] = string(state)
	}
	return Rule{Property: "state", Operator: "in", Value: values}
}

func anyOf(rules ...[]Node) Query {
	var all []Node
	for _, r := range rules {
		all = append(all, r...)
	}
	return Query{Combinator: "or", Rules: all}
}

func allOf(queries ...Node) Query {
	return Query{Combinator: "and", Rules: queries}
}

func (s Subject) Presets() []Preset {
	return []Preset{
		{
			Identifier: "waiting_for_me",
			Title:      "Waiting for me",
			Query:      allOf(anyOf(s.waitingForMeRules()), stateIn(StateAwaitingInput, StateFailed)),
			Empty:      "No work items are waiting for you or your teams.",
		},
		{
			Identifier: "active_work",
			Title:      "My active work",
			Query: allOf(
				anyOf([]Node{s.waitingOnUserRule()}, s.assigneeOrRequesterRules()),
				stateIn(StateQueued, StateAwaitingInput, StateRunning, StateFailed),
			),
			Empty: "You have no active work items.",
		},
		{
			Identifier: "past_work",
			Title:      "My past work",
			Query:      allOf(anyOf(s.assigneeOrRequesterRules()), stateIn(StateDone, StateCancelled)),
			Empty:      "You have no finished work items.",
		},
	}
}

func FactoryWorkPresets() []Preset {
	return []Preset{
		{
			Identifier: "active_work",
			Title:      "Active work",
			Query:      allOf(stateIn(StateQueued, StateAwaitingInput, StateRunning, StateFailed)),
			Empty:      "No work items are in progress.",
		},
		{
			Identifier: "past_work",
			Title:      "Past work",
			Query:      allOf(stateIn(StateDone, StateCancelled)),
			Empty:      "No work items have finished yet.",
		},
	}
}
