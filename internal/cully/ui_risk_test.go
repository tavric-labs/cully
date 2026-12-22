package cully

import "testing"

func TestUIBashRiskNormalizesCommands(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"git push origin main", uiRiskHigh},
		{"git -C x push", uiRiskHigh},
		{"git -c core.editor=vi --no-pager push origin", uiRiskHigh},
		{"git --git-dir /tmp/g --work-tree=/tmp/w push", uiRiskHigh},
		{"/usr/bin/git -C repo push --force", uiRiskHigh},
		{"/usr/bin/ssh host", uiRiskHigh},
		{"/usr/bin/scp a b:c", uiRiskHigh},
		{"/bin/rm -rf build", uiRiskHigh},
		{"ls && /bin/rm -rf build", uiRiskHigh},
		{"sudo /usr/bin/ssh host", uiRiskHigh},
		{"FOO=1 /usr/bin/ssh host", uiRiskHigh},
		{"env /usr/bin/ssh host", uiRiskHigh},
		{"git -C x reset --hard", uiRiskHigh},
		{"/usr/bin/git status", uiRiskLow},
		{"git -C x status", uiRiskLow},
		{"git -C x log --oneline", uiRiskLow},
		{"git -C x commit -m hi", uiRiskMedium},
		{"/bin/ls /home/me/ssh", uiRiskLow},
		{"cat /home/me/ssh", uiRiskLow},
		{"/bin/ls -la", uiRiskLow},
	}
	for _, c := range cases {
		if got, why := uiBashRisk(c.cmd); got != c.want {
			t.Errorf("uiBashRisk(%q) = %s (%s), want %s", c.cmd, got, why, c.want)
		}
	}
}
