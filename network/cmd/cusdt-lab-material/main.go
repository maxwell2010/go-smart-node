package main
import("encoding/hex";"encoding/json";"fmt";"os"; "github.com/ethereum/go-ethereum/common"; contracts "github.com/maxwell2010/go-smart-node/network/systemcontracts")
func main(){if len(os.Args)!=2 || !common.IsHexAddress(os.Args[1]){panic("expected public initializer address")}; b,e:=contracts.LiquidityPoolRuntime(common.HexToAddress(os.Args[1]));if e!=nil{panic(e)}; v:=map[string]string{"pool_runtime":"0x"+hex.EncodeToString(b)};r,e:=json.Marshal(v);if e!=nil{panic(e)};fmt.Println(string(r))}
