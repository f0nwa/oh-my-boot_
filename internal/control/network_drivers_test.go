package control

import "testing"

func TestEffectiveNetworkDriver(t *testing.T) {
	for _, tc := range []struct {
		name, own, global string
		rules             macRules
		want              EffectiveNetworkDriver
	}{
		{
			name:   "machine ipxe over prefix",
			own:    "ipxe",
			global: "snp",
			rules:  macRules{{ID: 7, Prefix: "a4:bb:6d:14:cb", Title: "Lab", NetworkDriver: "snp"}},
			want: EffectiveNetworkDriver{
				Driver:             "ipxe",
				Source:             "machine",
				InheritedDriver:    "snp",
				InheritedSource:    "prefix",
				InheritedPrefix:    "a4:bb:6d:14:cb",
				InheritedRuleID:    7,
				InheritedRuleTitle: "Lab",
			},
		},
		{
			name:   "machine snp over global",
			own:    "snp",
			global: "ipxe",
			want: EffectiveNetworkDriver{
				Driver:          "snp",
				Source:          "machine",
				InheritedDriver: "ipxe",
				InheritedSource: "global",
			},
		},
		{
			name:   "longest explicit",
			global: "snp",
			rules:  macRules{{ID: 1, Prefix: "a4:bb:6d", Title: "Short", NetworkDriver: "snp"}, {ID: 2, Prefix: "a4:bb:6d:14", Title: "Mid"}, {ID: 3, Prefix: "a4:bb:6d:14:cb", Title: "Long", NetworkDriver: "ipxe"}},
			want: EffectiveNetworkDriver{
				Driver:             "ipxe",
				Source:             "prefix",
				Prefix:             "a4:bb:6d:14:cb",
				RuleID:             3,
				RuleTitle:          "Long",
				InheritedDriver:    "ipxe",
				InheritedSource:    "prefix",
				InheritedPrefix:    "a4:bb:6d:14:cb",
				InheritedRuleID:    3,
				InheritedRuleTitle: "Long",
			},
		},
		{
			name:   "skip empty",
			global: "ipxe",
			rules:  macRules{{ID: 2, Prefix: "a4:bb:6d:14:cb", Title: "Empty"}, {ID: 1, Prefix: "a4:bb:6d", Title: "Short", NetworkDriver: "snp"}},
			want: EffectiveNetworkDriver{
				Driver:             "snp",
				Source:             "prefix",
				Prefix:             "a4:bb:6d",
				RuleID:             1,
				RuleTitle:          "Short",
				InheritedDriver:    "snp",
				InheritedSource:    "prefix",
				InheritedPrefix:    "a4:bb:6d",
				InheritedRuleID:    1,
				InheritedRuleTitle: "Short",
			},
		},
		{
			name: "old global",
			want: EffectiveNetworkDriver{
				Driver:          "ipxe",
				Source:          "global",
				InheritedDriver: "ipxe",
				InheritedSource: "global",
			},
		},
		{
			name:   "global snp",
			global: "snp",
			rules:  macRules{{ID: 1, Prefix: "bc:24:11", Title: "Other", NetworkDriver: "ipxe"}},
			want: EffectiveNetworkDriver{
				Driver:          "snp",
				Source:          "global",
				InheritedDriver: "snp",
				InheritedSource: "global",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := effectiveNetworkDriver(MachineInfo{MAC: "a4:bb:6d:14:cb:f7", NetworkDriver: tc.own}, tc.rules, tc.global)
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}
