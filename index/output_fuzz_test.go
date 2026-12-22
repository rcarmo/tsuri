package index

import (
	"context"
	"testing"
)

func FuzzOutput(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	for value := byte(0); value < 8; value++ {
		f.Add([]byte{value, 1, 2})
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 32 {
			t.Skip()
		}
		generation, client, assets := outputFixture(t, 1)
		ctx := context.Background()
		mutation := byte(0)
		index, offset := 0, 0
		if len(data) > 0 {
			mutation = data[0] % 8
		}
		if len(data) > 1 {
			index = int(data[1]) % len(generation.Objects)
		}
		if len(data) > 2 {
			offset = int(data[2]) % len(generation.Objects[index].Stored)
		}
		switch mutation {
		case 1:
			generation.Objects[index].Stored[offset] ^= 1
		case 2:
			generation.Objects = append(generation.Objects[:index], generation.Objects[index+1:]...)
		case 3:
			assets = append(assets, assets[0])
		case 4:
			assets[0].Bytes[0] ^= 1
		case 5:
			client.Size++
		case 6:
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
		case 7:
			assets[0].Path = "../outside"
		}
		output, err := NewOutput(ctx, generation, client, assets)
		if mutation == 0 {
			if err != nil || output == nil {
				t.Fatal("valid output rejected", err)
			}
		} else if err == nil || output != nil {
			t.Fatal("mutated output accepted or partially returned", mutation, err)
		}
	})
}
