param([Parameter(Mandatory)][string]$Manifest)
$ErrorActionPreference='Stop'
$keyPath=Join-Path $env:APPDATA 'StellaSoraCafe/Publisher/jp-hotfix-ed25519.dpapi'
$private=[Security.Cryptography.ProtectedData]::Unprotect([IO.File]::ReadAllBytes($keyPath),$null,[Security.Cryptography.DataProtectionScope]::CurrentUser)
try {
    [Convert]::ToBase64String($private) | node -e "
const c=require('crypto'),fs=require('fs');
const key=c.createPrivateKey({key:Buffer.from(fs.readFileSync(0,'utf8').trim(),'base64'),type:'pkcs8',format:'der'});
if(c.createPublicKey(key).export({format:'jwk'}).x!=='qlVZpNEdSH4XeJ2IUEuLBzSIcebVJGccSMRRM_gG_nA')throw Error('unexpected signing key');
const path=process.argv[1],data=fs.readFileSync(path);
fs.writeFileSync(path+'.signed',JSON.stringify({payload:data.toString('base64'),signature:c.sign(null,data,key).toString('base64')}),{flag:'wx'});
" $Manifest
    if($LASTEXITCODE){throw 'Signing failed'}
} finally { [Array]::Clear($private,0,$private.Length) }
