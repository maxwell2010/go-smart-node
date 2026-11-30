// Offline proof verifier. Reads public proofs only; no network or signing.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	ics23 "github.com/cosmos/ics23/go"
	"github.com/ethereum/go-ethereum/common"
	"io"
	inclusion "mintcandy/bridge/inclusion"
	"os"
)

type request struct {
	Mode                                                string
	Roots                                               inclusion.RootSet
	Proof                                               inclusion.EventProof
	Expected                                            inclusion.ExpectedLog
	Account                                             inclusion.AccountProof
	Slot, Value                                         common.Hash
	StorageNodes                                        [][]byte
	AppHash, Store, Key, Record, InnerProto, OuterProto []byte
}

func run() error {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, (8<<20)+1))
	if err != nil {
		return err
	}
	if len(raw) > 8<<20 {
		return errors.New("request too large")
	}
	var req request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&req); err != nil {
		return err
	}
	var extra interface{}
	if dec.Decode(&extra) != io.EOF {
		return errors.New("trailing JSON")
	}
	out := map[string]interface{}{"status": "VERIFIED_MEMBERSHIP_ONLY", "finalityVerifiedByThisProgram": false}
	switch req.Mode {
	case "event":
		event, err := inclusion.VerifyEvent(req.Roots, req.Proof, req.Expected)
		if err != nil {
			return err
		}
		out["event"] = event
	case "storage":
		if err = req.Roots.Validate(); err != nil {
			return err
		}
		if err = inclusion.VerifyStorage(req.Roots.StateRoot, req.Account, req.Slot, req.Value, req.StorageNodes); err != nil {
			return err
		}
	case "cosmos":
		var inner, outer ics23.CommitmentProof
		if len(req.InnerProto) > inclusion.MaxProofBytes || len(req.OuterProto) > inclusion.MaxProofBytes {
			return errors.New("oversized protobuf")
		}
		if err = inner.Unmarshal(req.InnerProto); err != nil {
			return err
		}
		if err = outer.Unmarshal(req.OuterProto); err != nil {
			return err
		}
		if err = inclusion.VerifyCosmosStore(req.AppHash, req.Store, req.Key, req.Record, &inner, &outer); err != nil {
			return err
		}
	default:
		return errors.New("unsupported proof mode")
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
