#!/bin/sh
# Creates the certificate every new box of a stage shares to register itself, and stores it in SSM
# Parameter Store as /<product>/<stage>/box/claim, where preparing a box reads it. The private key is
# never printed or written to disk.
#
#   AWS_PROFILE=acme AWS_REGION=us-east-2 deploy/aws/create-claim.sh acme dev
#
# Deploy stage.yml first: it creates the policy.
set -eu

product=${1:?usage: create-claim.sh <product> <stage>}
stage=${2:?usage: create-claim.sh <product> <stage>}
name="/$product/$stage/box/claim"

# Replacing it means preparing every unregistered box again, so that is a decision, not a second run.
# Any failure other than "it does not exist" stops here too.
if found=$(aws ssm get-parameter --name "$name" --query Parameter.Name --output text 2>&1); then
	echo "$name already exists, nothing was created" >&2
	exit 1
elif ! printf '%s' "$found" | grep -q ParameterNotFound; then
	printf '%s\n' "$found" >&2
	exit 1
fi

created=$(aws iot create-keys-and-certificate --set-as-active --output json)
field() { printf '%s' "$created" | python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
arn=$(field certificateArn)
id=$(field certificateId)

# A certificate that was not stored is useless and still valid: remove it.
undo() {
	aws iot detach-policy --policy-name "$product-$stage-box-claim" --target "$arn" 2>/dev/null || true
	aws iot update-certificate --certificate-id "$id" --new-status INACTIVE || true
	aws iot delete-certificate --certificate-id "$id" || true
	echo "nothing was stored, the new certificate was removed" >&2
}
trap undo EXIT

aws iot attach-policy --policy-name "$product-$stage-box-claim" --target "$arn"
printf '%s' "$created" | python3 -c '
import json, sys
created = json.load(sys.stdin)
sys.stdout.write(json.dumps({"certificatePem": created["certificatePem"], "privateKey": created["keyPair"]["PrivateKey"]}))
' | aws ssm put-parameter --name "$name" --type SecureString --value file:///dev/stdin >/dev/null
trap - EXIT
echo "stored $name ($arn)"
