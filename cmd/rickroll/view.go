package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/akkariin/rickroll/internal/config"
	"github.com/akkariin/rickroll/internal/stats"
)

func runView(args []string) error {
	fs := flag.NewFlagSet("view", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", config.DefaultPath, "path to YAML config")
	limit := fs.Int("limit", 20, "number of recent visitors to show (0 = all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	visits, err := stats.Read(cfg.Stats.File)
	if err != nil {
		return fmt.Errorf("read %s: %w", cfg.Stats.File, err)
	}
	printVisits(os.Stdout, cfg.Stats.File, visits, *limit)
	return nil
}

type ipSummary struct {
	ip       string
	count    int
	total    time.Duration
	lastSeen time.Time
}

func printVisits(w io.Writer, path string, visits []stats.Visit, limit int) {
	fmt.Fprintln(w, "Rickroll 访客统计")
	fmt.Fprintf(w, "数据文件: %s\n", path)

	sort.SliceStable(visits, func(i, j int) bool { return visits[i].Started.Before(visits[j].Started) })
	if len(visits) == 0 {
		fmt.Fprintln(w, "\n暂无记录。只有成功认证并至少触发过一次 Rickroll 的连接才会被统计。")
		return
	}

	var (
		totalDuration  time.Duration
		totalPlaybacks int
		byIP           = make(map[string]*ipSummary)
		ipWidth        = 15
	)
	for _, v := range visits {
		d := v.Duration()
		totalDuration += d
		totalPlaybacks += v.Playbacks
		if len(v.IP) > ipWidth {
			ipWidth = len(v.IP)
		}
		s, ok := byIP[v.IP]
		if !ok {
			s = &ipSummary{ip: v.IP}
			byIP[v.IP] = s
		}
		s.count++
		s.total += d
		if v.Ended.After(s.lastSeen) {
			s.lastSeen = v.Ended
		}
	}
	if ipWidth > 39 {
		ipWidth = 39
	}

	fmt.Fprintf(w, "\n被 Rickroll 的成功连接: %d\n", len(visits))
	fmt.Fprintf(w, "独立 IP: %d\n", len(byIP))
	fmt.Fprintf(w, "总连接时长: %s\n", formatDuration(totalDuration))
	fmt.Fprintf(w, "平均连接时长: %s\n", formatDuration(totalDuration/time.Duration(len(visits))))
	fmt.Fprintf(w, "总播放次数: %d\n", totalPlaybacks)

	start := 0
	if limit > 0 && len(visits) > limit {
		start = len(visits) - limit
	}
	recent := visits[start:]
	fmt.Fprintf(w, "\n最近访客（%d 条）:\n", len(recent))
	fmt.Fprintf(w, "  %-19s  %-*s  %-10s  %s\n", "时间", ipWidth, "IP", "连接时长", "播放")
	for i := len(recent) - 1; i >= 0; i-- {
		v := recent[i]
		fmt.Fprintf(w, "  %-19s  %-*s  %-10s  %d\n",
			v.Started.Local().Format("2006-01-02 15:04:05"),
			ipWidth, truncate(v.IP, ipWidth),
			formatDuration(v.Duration()), v.Playbacks)
	}

	summaries := make([]*ipSummary, 0, len(byIP))
	for _, s := range byIP {
		summaries = append(summaries, s)
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].count != summaries[j].count {
			return summaries[i].count > summaries[j].count
		}
		if summaries[i].total != summaries[j].total {
			return summaries[i].total > summaries[j].total
		}
		return summaries[i].lastSeen.After(summaries[j].lastSeen)
	})
	fmt.Fprintln(w, "\n按 IP 汇总:")
	fmt.Fprintf(w, "  %-*s  %5s  %-10s  %s\n", ipWidth, "IP", "次数", "总时长", "最后出现")
	for _, s := range summaries {
		fmt.Fprintf(w, "  %-*s  %5d  %-10s  %s\n",
			ipWidth, truncate(s.ip, ipWidth), s.count, formatDuration(s.total),
			s.lastSeen.Local().Format("2006-01-02 15:04:05"))
	}
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(time.Second).String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
