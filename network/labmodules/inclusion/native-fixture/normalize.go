// Normalize already-verified fixed-spec ICS23 proofs for the Solidity adapter.
package main
import (
 "encoding/json"
 "encoding/hex"
 "io"
 "os"
 "fmt"
 ics23 "github.com/cosmos/ics23/go"
 inclusion "mintcandy/bridge/inclusion"
)
type request struct{Mode string;AppHash,Store,Key,Record,InnerProto,OuterProto []byte}
type inner struct{Prefix string `json:"prefix"`;Suffix string `json:"suffix"`}
type proof struct{LeafPrefix string `json:"leafPrefix"`;Path []inner `json:"path"`}
func normalize(p *ics23.CommitmentProof)proof{e:=p.GetExist();o:=proof{LeafPrefix:hex0(e.Leaf.Prefix),Path:[]inner{}};for _,x:=range e.Path{o.Path=append(o.Path,inner{hex0(x.Prefix),hex0(x.Suffix)})};return o}
func hex0(b []byte)string{return "0x"+hex.EncodeToString(b)}
func main(){var r request;if err:=json.NewDecoder(io.LimitReader(os.Stdin,8<<20)).Decode(&r);err!=nil{panic(err)};var a,b ics23.CommitmentProof;if err:=a.Unmarshal(r.InnerProto);err!=nil{panic(err)};if err:=b.Unmarshal(r.OuterProto);err!=nil{panic(err)};if err:=inclusion.VerifyCosmosStore(r.AppHash,r.Store,r.Key,r.Record,&a,&b);err!=nil{panic(err)};out:=map[string]interface{}{"status":"VERIFIED_FIXED_ICS23_NORMALIZED","appHash":hex0(r.AppHash),"store":hex0(r.Store),"key":hex0(r.Key),"value":hex0(r.Record),"inner":normalize(&a),"outer":normalize(&b),"finalityVerifiedByThisProgram":false};if err:=json.NewEncoder(os.Stdout).Encode(out);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
