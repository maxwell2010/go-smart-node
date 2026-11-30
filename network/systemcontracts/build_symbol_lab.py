#!/usr/bin/env python3
"""Separate test-only artifacts. Does not overwrite any baseline artifact."""
from pathlib import Path
p=Path(__file__).with_name("build.py")
code=p.read_text()
inject='''    for unit in ["sources/DecimalTokenCenter.sol", "owned/DecimalTokenCenter.sol"]:
        text = sources[unit]["content"]
        before = "return $._symbol;"
        after = "bytes memory value = bytes(_getERC20Storage()._symbol); for (uint256 i; i < value.length; ++i) { if (value[i] >= 0x61 && value[i] <= 0x7a) value[i] = bytes1(uint8(value[i]) - 32); } return string(value);"
        assert text.count(before) == 1, unit
        text = text.replace(before, after)
        before = "return _getTokenCenterStorage()._tokens[symbol];"
        after = "bytes memory key = bytes(symbol); for (uint256 i; i < key.length; ++i) { if (key[i] >= 0x41 && key[i] <= 0x5a) key[i] = bytes1(uint8(key[i]) + 32); } return _getTokenCenterStorage()._tokens[string(key)];"
        assert text.count(before) == 1, unit
        sources[unit]["content"] = text.replace(before, after)
'''
code=code.replace("    targets = {",inject+"    targets = {",1)
code=code.replace("    output_fields =",'''    targets = {"sources/DecimalTokenCenter.sol": ["DRC20", "DRC20Reserveless"], "NewNetworkTokenCenter.sol": ["NewNetworkTokenCenter"], "NewNetworkReadableProxies.sol": ["NewNetworkTokenReadableProxy"]}
    output_fields =''',1)
code=code.replace('"sourceManifestSha256":', '"symbolSourcesSha256": {k: hashlib.sha256(v["content"].encode()).hexdigest() for k,v in sources.items()}, "sourceManifestSha256":')
code=code.replace('artifact = {"contractName": target,', 'artifact = {"artifactName": "SymbolLab"+target, "contractName": target,')
code=code.replace('(target + ".json")', '("SymbolLab" + target + ".json")')
code=code.replace("    build_liquidity_pool(compiler, directory)", "    # No baseline artifacts modified.")
exec(compile(code,str(p),"exec"),{"__file__":str(p),"__name__":"__main__"})

