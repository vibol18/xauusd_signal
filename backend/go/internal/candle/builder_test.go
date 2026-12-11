package candle

import (
	"testing"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

func tick(symbol string, sec int64, bid, ask float64) models.Tick {
	return models.Tick{Symbol: symbol, Time: sec, Bid: bid, Ask: ask, Volume: 1}
}

func awaitCandle(t *testing.T, b *Builder) models.Candle {
	t.Helper()
	select {
	case c := <-b.Candles():
		return c
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for closed candle")
		return models.Candle{}
	}
}

func TestBuilderEmitsOnM1BucketClose(t *testing.T) {
	bucket := int64(1730000000/60) * 60
	store := NewStore("XAUUSD", 100)
	b := New("XAUUSD", []string{models.TFM1}, store, 8)

	b.OnTick(tick("XAUUSD", bucket+10, 2650.00, 2650.20)) // mid 2650.10
	b.OnTick(tick("XAUUSD", bucket+30, 2649.80, 2650.00)) // mid 2649.90
	b.OnTick(tick("XAUUSD", bucket+65, 2651.00, 2651.40)) // mid 2651.20 -> closes bucket

	c := awaitCandle(t, b)
	if c.Time != bucket || !c.Closed {
		t.Fatalf("unexpected closed candle: time=%d closed=%v (want %d, true)", c.Time, c.Closed, bucket)
	}
	if c.Open != 2650.10 || c.High != 2650.10 || c.Low != 2649.90 || c.Close != 2649.90 {
		t.Fatalf("unexpected OHLC: %+v", c)
	}
	if c.Volume != 2 {
		t.Fatalf("volume = %v, want 2", c.Volume)
	}
	if got := store.Recent(models.TFM1, 10); len(got) != 1 || got[0].Time != bucket {
		t.Fatalf("store did not retain closed candle: %+v", got)
	}
	partial, ok := b.Partial(models.TFM1)
	if !ok || partial.Time != bucket+60 || partial.Open != 2651.20 || partial.Closed {
		t.Fatalf("unexpected partial candle: %+v (ok=%v)", partial, ok)
	}
}

func TestBuilderUsesAlignedBoundaries(t *testing.T) {
	// Two ticks late in one M5 bucket and one in the next bucket.
	base := int64(1730000000/300) * 300
	b := New("XAUUSD", []string{models.TFM5}, nil, 4)
	b.OnTick(tick("XAUUSD", base+100, 2650, 2650.2)) // mid 2650.1
	b.OnTick(tick("XAUUSD", base+200, 2651, 2651.2)) // mid 2651.1
	b.OnTick(tick("XAUUSD", base+301, 2652, 2652.2)) // closes base bucket
	c := awaitCandle(t, b)
	if c.Time != base || c.Close != 2651.1 {
		t.Fatalf("M5 candle = %+v, want time %d close 2651.1", c, base)
	}
}

func TestBucketStart(t *testing.T) {
	cases := []struct {
		tf   string
		time int64
		want int64
	}{
		{models.TFM1, 1730000030, 1729999980},
		{models.TFM5, 1730000300, 1730000100},
		{models.TFM15, 1730000900, 1730000700},
		{models.TFH4, 1730000000, 1729987200},
		{models.TFD1, 1730000000, 1729987200},
	}
	for _, tc := range cases {
		got, err := models.BucketStart(tc.time, tc.tf)
		if err != nil {
			t.Fatalf("BucketStart(%d, %s): %v", tc.time, tc.tf, err)
		}
		if got != tc.want {
			t.Errorf("BucketStart(%d, %s) = %d, want %d", tc.time, tc.tf, got, tc.want)
		}
	}
	if _, err := models.BucketStart(0, "BAD"); err == nil {
		t.Error("expected error for invalid timeframe")
	}
}

func TestStoreMergeBackfillDedupe(t *testing.T) {
	s := NewStore("XAUUSD", 10)
	makeCandle := func(ts int64, close float64) models.Candle {
		return models.Candle{Symbol: "XAUUSD", Timeframe: models.TFM15, Time: ts,
			Open: close, High: close, Low: close, Close: close, Volume: 1, Closed: true}
	}
	s.MergeBackfill([]models.Candle{
		makeCandle(300, 3), makeCandle(100, 1), makeCandle(200, 2),
		makeCandle(200, 22), makeCandle(400, 4),
	})
	got := s.Recent(models.TFM15, 10)
	if len(got) != 4 {
		t.Fatalf("got %d candles, want 4: %+v", len(got), got)
	}
	for i, want := range []int64{100, 200, 300, 400} {
		if got[i].Time != want {
			t.Errorf("candle[%d].Time = %d, want %d", i, got[i].Time, want)
		}
	}
	if got[1].Close != 22 {
		t.Errorf("duplicate was not replaced: close=%v", got[1].Close)
	}
}

func TestBuilderIgnoresWrongSymbol(t *testing.T) {
	b := New("XAUUSD", []string{models.TFM1}, nil, 2)
	b.OnTick(tick("EURUSD", 1730000000, 1.1, 1.2))
	if _, ok := b.Partial(models.TFM1); ok {
		t.Fatal("tick with wrong symbol created a partial candle")
	}
}
