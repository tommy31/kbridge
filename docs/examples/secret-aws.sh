# The access key pair goes in the controller namespace, under the Secret that the ProviderConfig names.
read -rs AWS_ACCESS_KEY_ID
read -rs AWS_SECRET_ACCESS_KEY
kubectl -n kbridge create secret generic aws-credentials \
  --from-file=accessKeyId=<(printf '%s' "$AWS_ACCESS_KEY_ID") \
  --from-file=secretAccessKey=<(printf '%s' "$AWS_SECRET_ACCESS_KEY")
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY
