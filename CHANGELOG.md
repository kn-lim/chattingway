# Changelog

## [3.0.0](https://github.com/kn-lim/chattingway/compare/v2.5.0...v3.0.0) (2027-01-01)


### ⚠ BREAKING CHANGES

* **gameserver:** module path is now github.com/kn-lim/chattingway/v3; rcon and mcstatus are removed
* **cloudflare:** replace CreateDNSRecord with UpsertDNSRecord
* **aws:** run shell commands through SSM and remove Route53 helpers

### Features

* **aws:** run shell commands through SSM and remove Route53 helpers ([2bbfe16](https://github.com/kn-lim/chattingway/commit/2bbfe168dbb351eb81c9da9bb9c31479465b7af2))
* **cloudflare:** replace CreateDNSRecord with UpsertDNSRecord ([1ea0098](https://github.com/kn-lim/chattingway/commit/1ea0098a1f64bbdafdc6bbbc29b1fd49ea88edeb))
* **gameserver:** add gameserver package and move to module v3 ([a722d50](https://github.com/kn-lim/chattingway/commit/a722d50c965393c98cf061b7168ac7a9ef40158c))


### Bug Fixes

* **deps:** update aws-sdk-go-v2 monorepo ([#63](https://github.com/kn-lim/chattingway/issues/63)) ([a7abaec](https://github.com/kn-lim/chattingway/commit/a7abaec1f8def4f7588c05cae01d1419b024fab3))
* **deps:** update module github.com/cloudflare/cloudflare-go/v7 to v7.16.0 ([#65](https://github.com/kn-lim/chattingway/issues/65)) ([208a023](https://github.com/kn-lim/chattingway/commit/208a02339f88c8cd31938eb5f71b5a4afad6ddb3))
* **gamble:** limit dice count, sides, and input length in Roll ([d855e4c](https://github.com/kn-lim/chattingway/commit/d855e4c6b7ba7214bfa4d4d049a6bafbfe8863ac))

## [2.5.0](https://github.com/kn-lim/chattingway/compare/v2.4.0...v2.5.0) (2026-11-23)


### Features

* **deps:** update aws-sdk-go-v2 monorepo ([#50](https://github.com/kn-lim/chattingway/issues/50)) ([29d0315](https://github.com/kn-lim/chattingway/commit/29d0315ba429a65df5ed94d0963c4f5f56e14a47))
* **deps:** Update module github.com/cloudflare/cloudflare-go/v7 (v7.10.0 ➔ v7.15.0) ([#52](https://github.com/kn-lim/chattingway/issues/52)) ([4e2a082](https://github.com/kn-lim/chattingway/commit/4e2a0823762785b94902f1386e5582087cded755))
* **mise:** replace pre-commit with prek ([8e1e430](https://github.com/kn-lim/chattingway/commit/8e1e43013836ecc8a822812a63c434e30dabb3ac))
