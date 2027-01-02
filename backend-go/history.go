package main

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata" // Day boundaries must not depend on the image.

	"github.com/jackc/pgx/v5"
)

const (
	historyDays  = 30
	historyHours = 7 * 24
	// The log on a page stays readable; the totals still count every outage.
	historyOutages = 100
)

var siteZone = func() *time.Location {
	zone, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		panic(err)
	}
	return zone
}()

// Players summarizes the successful checks of one bucket; nil means there were none.
type Players struct {
	Peak    *int     `json:"peak"`
	Average *float64 `json:"average"`
	sum     int
	checks  int
}

func (p *Players) add(count int) {
	p.sum += count
	p.checks++
	average := float64(p.sum) / float64(p.checks)
	p.Average = &average
	if p.Peak == nil || count > *p.Peak {
		p.Peak = &count
	}
}

type HistoryHour struct {
	Start time.Time `json:"start"`
	// False when nothing was checked; true with a nil peak means the server was down.
	Checked bool `json:"checked"`
	Players
}

// HistoryDay is a calendar day in Kyiv. Percent is nil when nothing was observed.
type HistoryDay struct {
	Date        string   `json:"date"`
	Percent     *float64 `json:"percent"`
	DownSeconds float64  `json:"downSeconds"`
	Players
	start, end    time.Time
	known, online float64
}

type HistoryPeriod struct {
	Uptime
	Outages     int     `json:"outages"`
	DownSeconds float64 `json:"downSeconds"`
}

type OutageEntry struct {
	Reason    string     `json:"reason"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

type History struct {
	ID      int           `json:"id"`
	Week    HistoryPeriod `json:"week"`
	Month   HistoryPeriod `json:"month"`
	Hours   []HistoryHour `json:"hours"`
	Days    []HistoryDay  `json:"days"`
	Outages []OutageEntry `json:"outages"`
}

// overlap returns how many seconds of [from,to) lie inside [start,end).
func overlap(from, to, start, end time.Time) float64 {
	if from.Before(start) {
		from = start
	}
	if to.After(end) {
		to = end
	}
	return max(0, to.Sub(from).Seconds())
}

// historyBuilder folds observations, oldest first, without keeping them in memory.
type historyBuilder struct {
	now                     time.Time
	validity                time.Duration
	history                 History
	weekKnown, weekOnline   float64
	monthKnown, monthOnline float64
	last                    *Point
}

func newHistoryBuilder(id int, now time.Time, validity time.Duration) *historyBuilder {
	b := &historyBuilder{now: now, validity: validity, history: History{ID: id, Hours: make([]HistoryHour, historyHours), Days: make([]HistoryDay, historyDays), Outages: []OutageEntry{}}}
	hour := now.UTC().Truncate(time.Hour)
	for i := range b.history.Hours {
		b.history.Hours[i].Start = hour.Add(time.Duration(i-historyHours+1) * time.Hour)
	}
	year, month, day := now.In(siteZone).Date()
	for i := range b.history.Days {
		start := time.Date(year, month, day+i-historyDays+1, 0, 0, 0, 0, siteZone)
		b.history.Days[i] = HistoryDay{Date: start.Format(time.DateOnly), start: start, end: time.Date(year, month, day+i-historyDays+2, 0, 0, 0, 0, siteZone)}
	}
	return b
}

func (b *historyBuilder) add(p Point) {
	b.close(p.Date)
	b.last = &p
	hours := b.history.Hours
	if i := int(p.Date.Sub(hours[0].Start) / time.Hour); !p.Date.Before(hours[0].Start) && i < len(hours) {
		hours[i].Checked = true
		if p.IsOnline {
			hours[i].add(p.OnlineCount)
		}
	}
	for i := range b.history.Days {
		if d := &b.history.Days[i]; p.IsOnline && !p.Date.Before(d.start) && p.Date.Before(d.end) {
			d.add(p.OnlineCount)
		}
	}
}

// close ends the previous observation: it holds until the next one, but no longer than validity.
func (b *historyBuilder) close(next time.Time) {
	if b.last == nil {
		return
	}
	from, to := b.last.Date, b.last.Date.Add(b.validity)
	if next.Before(to) {
		to = next
	}
	count := func(known, online *float64, start, end time.Time) {
		seconds := overlap(from, to, start, end)
		*known += seconds
		if b.last.IsOnline {
			*online += seconds
		}
	}
	count(&b.weekKnown, &b.weekOnline, b.now.AddDate(0, 0, -7), b.now)
	count(&b.monthKnown, &b.monthOnline, b.now.AddDate(0, 0, -historyDays), b.now)
	for i := range b.history.Days {
		d := &b.history.Days[i]
		count(&d.known, &d.online, d.start, d.end)
	}
}

func (b *historyBuilder) finish() *History {
	b.close(b.now)
	h := &b.history
	h.Week.Uptime = summarizeUptime(7, b.weekKnown, b.weekOnline)
	h.Month.Uptime = summarizeUptime(historyDays, b.monthKnown, b.monthOnline)
	for i := range h.Days {
		if d := &h.Days[i]; d.known > 0 {
			percent := d.online / d.known * 100
			d.Percent = &percent
			d.DownSeconds = d.known - d.online
		}
	}
	return h
}

// History returns nil for a server that is missing or hidden.
func (s *Store) History(ctx context.Context, id int) (*History, error) {
	// One snapshot, so the log and the charts describe the same moment.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	var now time.Time
	err = tx.QueryRow(ctx, `SELECT now() FROM servers WHERE id=$1 AND NOT hidden`, id).Scan(&now)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	validity := time.Duration(s.observationSeconds() * float64(time.Second))
	b := newHistoryBuilder(id, now, validity)
	month := now.AddDate(0, 0, -historyDays)
	rows, err := tx.Query(ctx, `SELECT is_online,COALESCE(online_count,0),date FROM statuses
 WHERE server_id=$1 AND date>=$2 AND date<=$3 ORDER BY date,id`, id, month.Add(-validity), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		if err = rows.Scan(&p.IsOnline, &p.OnlineCount, &p.Date); err != nil {
			return nil, err
		}
		b.add(p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	h := b.finish()
	outages, err := tx.Query(ctx, `SELECT reason,started_at,ended_at FROM outages
 WHERE server_id=$1 AND (ended_at IS NULL OR ended_at>$2) ORDER BY started_at DESC,id DESC`, id, month)
	if err != nil {
		return nil, err
	}
	defer outages.Close()
	week := now.AddDate(0, 0, -7)
	for outages.Next() {
		var o OutageEntry
		if err = outages.Scan(&o.Reason, &o.StartedAt, &o.EndedAt); err != nil {
			return nil, err
		}
		end := now
		if o.EndedAt != nil {
			end = *o.EndedAt
		}
		h.Month.Outages++
		h.Month.DownSeconds += overlap(o.StartedAt, end, month, now)
		if end.After(week) {
			h.Week.Outages++
			h.Week.DownSeconds += overlap(o.StartedAt, end, week, now)
		}
		if len(h.Outages) < historyOutages {
			h.Outages = append(h.Outages, o)
		}
	}
	return h, outages.Err()
}
