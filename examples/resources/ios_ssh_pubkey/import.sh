# Import by the user and the public key.
terraform import ios_ssh_pubkey.laptop "operator $(cat ~/.ssh/id_rsa.pub)"

# Or by the user and the key-hash the router shows. The next apply then
# fills in public_key, and sends nothing.
terraform import ios_ssh_pubkey.laptop "operator 0123456789ABCDEF0123456789ABCDEF"
