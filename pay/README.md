# IPTV OS Pay

Crypto payments straight into the seller's own wallet. IPTV OS Pay is a small
service in front of an **unmodified** [Bitcart](https://github.com/bitcart/bitcart),
installed as a Bitcart Docker plugin.

- Nobody else holds the money: only public keys and receiving addresses are
  stored. Private keys and recovery phrases are refused.
- Every seller has a store of their own: the panel owner, and each reseller.
- BTC, LTC, TRX, ETH, BNB, and USDT/USDC on their networks.

## Install

A fresh Linux server (2 GB memory, 15 GB disk), not the one the panel runs on,
and one DNS record: `*.pay.example.com  A  <server address>`.

    git clone https://github.com/IPTVOS/iptvos && cd iptvos
    sudo pay/deploy/install.sh --domain pay.example.com --email you@example.com

It ends with an address and a pairing code for the panel. `--testnet` uses test
coins (Bitcoin and Litecoin only). [`deploy/cloud-init.yaml`](deploy/cloud-init.yaml)
does the same at a hosting provider without logging in.

## Look after it

| | |
| --- | --- |
| Update Bitcart | `cd /opt/iptvos-pay/bitcart-docker && ./update.sh` |
| Update IPTV OS Pay | `git pull`, then run `install.sh` again with the same options |
| Back up | `cd /opt/iptvos-pay/bitcart-docker && ./backup.sh` (includes IPTV OS Pay) |
| Code for another store | `iptvos-pay pair "name"` in the container; `install.sh` prints the full command |
| Lost wallet key | `iptvos-pay wallet-key <store id>` in the container |

The API is in [`docs/iptvos-pay-api.md`](../docs/iptvos-pay-api.md).

## Licence

MIT, see [LICENSE](LICENSE). It covers this folder. The rest of the repository
keeps its own licence, and the IPTV OS name and logo are not part of either.
