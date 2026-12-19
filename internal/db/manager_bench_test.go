package db

import (
	"context"
	"testing"
)

func BenchmarkManagerAcquireReused(b *testing.B) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("bench"), nil, nil)
	defer m.Close()
	ctx := context.Background()
	sess, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		b.Fatal(err)
	}
	_ = sess
	release()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, release, err := m.Acquire(ctx, "fake")
		if err != nil {
			b.Fatal(err)
		}
		release()
	}
}

func BenchmarkManagerProfileLookup(b *testing.B) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("bench"), nil, nil)
	defer m.Close()
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := m.Profile("fake"); !ok {
			b.Fatal("missing profile")
		}
	}
}
