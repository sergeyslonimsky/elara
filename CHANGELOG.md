# Changelog

All notable changes to Elara are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
the project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Entries are generated from [Conventional Commits](https://www.conventionalcommits.org/)
by [git-cliff](https://git-cliff.org) — see `cliff.toml`.

## [0.10.1](https://github.com/sergeyslonimsky/elara/releases/tag/v0.10.1) — 2026-12-22

### Bug fixes

- **build:** Build with Go 1.27.5 for standard library security fixes ([ac2e6dd](https://github.com/sergeyslonimsky/elara/commit/ac2e6ddac25635e876f6eabdba54ca042707168e))

**Full diff:** [v0.10.0...v0.10.1](https://github.com/sergeyslonimsky/elara/compare/v0.10.0...v0.10.1)

## [0.10.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.10.0) — 2026-12-22

### ⚠ Breaking changes

- **groups:** GroupService.CreateGroup takes initial_member_ids and UpdateGroupMembers takes add_user_ids / remove_user_ids, all user UUIDs. The binary wire format is unchanged, but JSON clients must use the new field names, and email values are now rejected.

### Bug fixes

- **groups:** Address group members by user ID ([713a48b](https://github.com/sergeyslonimsky/elara/commit/713a48ba51f9e121e95bcef01c1b312abd16a527))
- **web:** Show labels in the group permission selects ([fa63171](https://github.com/sergeyslonimsky/elara/commit/fa63171fcfe017e8c27aecc6a8aaee9607003c34))

### Testing

- **web:** Cover the export ZIP layout and import conflict choices ([53b1113](https://github.com/sergeyslonimsky/elara/commit/53b1113d96790d5ea7e1c31eddb27dafd146a2a0))

### Other changes

- **web:** Apply formatter ([a7bde12](https://github.com/sergeyslonimsky/elara/commit/a7bde12f1c498cc8c496c3aac6cd232c322d9b6d))

**Full diff:** [v0.9.0...v0.10.0](https://github.com/sergeyslonimsky/elara/compare/v0.9.0...v0.10.0)

## [0.9.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.9.0) — 2026-12-14

### ⚠ Breaking changes

- **general:** Config files are selected with CONFIG_FILES instead of APP_CONFIG_FILE_PATH / APP_CONFIG_FILE_PATHS, and a path is always a file (a directory is no longer expanded to config.yaml). Remote config from etcd (APP_CONFIG_ETCD_*) is removed. Values are parsed strictly: a bare number is no longer a duration, an unquoted 1 is no longer a bool, and a fraction is no longer an int; such values fall back to the default with a warning. /readyz reports not ready during startup and shutdown, and the gRPC health service answers NOT_FOUND for unknown service names.

### Features

- **auth:** Add personal access tokens for users ([435a626](https://github.com/sergeyslonimsky/elara/commit/435a626d5e05cce308837d0f03ce2b0c78de88ab))
- **web:** Manage personal access tokens in the profile ([0fa8555](https://github.com/sergeyslonimsky/elara/commit/0fa8555d06c968762929e3a0dd622d361df355f8))
- **etcd:** Accept personal access tokens on the etcd port ([fb9fb0f](https://github.com/sergeyslonimsky/elara/commit/fb9fb0f734bb491ca64f1b5fa10c39250993c5ee))
- **etcd:** Serve HashKV and read-only user and role RPCs to superadmin PATs ([3c6feb1](https://github.com/sergeyslonimsky/elara/commit/3c6feb100d6af2868ebe50d25922998223bb18fa))
- **etcd:** Allocate one revision per write transaction ([82ea146](https://github.com/sergeyslonimsky/elara/commit/82ea146c4f2a841bb292b28de2c94a34f5c794db))
- **etcd:** Record full per-revision key state with tombstones ([3ced503](https://github.com/sergeyslonimsky/elara/commit/3ced50384296cb97f5f90bc97a0d68ababeb84d7))
- **etcd:** Bound revision history with a configurable retention window ([c1e45f1](https://github.com/sergeyslonimsky/elara/commit/c1e45f13a1be545a8a12975842cc78d68f70a29d))
- **storage:** Add a backend-agnostic database snapshot ([241cb60](https://github.com/sergeyslonimsky/elara/commit/241cb6051546e75bcad49855ee4bce5c476382ed))
- **etcd:** Serve Maintenance.Snapshot for online backup ([97006be](https://github.com/sergeyslonimsky/elara/commit/97006bef5721f97ed1247ce2d24a843cda46ca68))
- **storage:** Add InTx and InReadTx result helpers ([a24cc54](https://github.com/sergeyslonimsky/elara/commit/a24cc5440c96d31a0879cf3863227c41ed5c1e37))
- **bbolt:** Add Each for keyed, decoded iteration ([42f6147](https://github.com/sergeyslonimsky/elara/commit/42f6147421a9d48f8dab1e709651f8501cedeb0d))
- **etcd:** Support Put ignore_value ([23a8e64](https://github.com/sergeyslonimsky/elara/commit/23a8e64de7b7ac06f3ece012a40e525ebd6c44a6))
- **etcd:** Send periodic progress notifications to progress_notify watches ([5ed22a2](https://github.com/sergeyslonimsky/elara/commit/5ed22a2140346fb4ca5481b6c23bc8cdd6a18f1a))
- **etcd:** Serve Auth.AuthStatus ([45a0489](https://github.com/sergeyslonimsky/elara/commit/45a04891de30e7b32c0dad022b4b8337cd577a17))
- **namespace:** Accept any name an etcd key segment can hold ([760156c](https://github.com/sergeyslonimsky/elara/commit/760156cb5cb608178f16bb1707edf3788827c3c7))
- **etcd:** Serve KV.RangeStream ([a9847e1](https://github.com/sergeyslonimsky/elara/commit/a9847e11f104d0b21b0f6cab9f7c6516a5e22954))
- **http:** Check Origin on state-changing requests ([57fad72](https://github.com/sergeyslonimsky/elara/commit/57fad7251cb5325770b3c7c408a5b8005ec4013d))
- **sessions:** List and revoke sessions over ConnectRPC ([5dd9e11](https://github.com/sergeyslonimsky/elara/commit/5dd9e112a7b2f774ea128f797b6ea1e890d8e693))
- **web:** Show and revoke sessions in the profile and user pages ([bcc6d1a](https://github.com/sergeyslonimsky/elara/commit/bcc6d1a7d3d4157821361e29583ce394b869c4a8))
- **cli:** Log in from the terminal through the browser ([90a0b99](https://github.com/sergeyslonimsky/elara/commit/90a0b99997a1de2404d8ea7be69ad1e71cbcbe7b))
- **web:** Approve a CLI login on a consent page ([accc44a](https://github.com/sergeyslonimsky/elara/commit/accc44a5a9c094aa018a546ab096e8ec06443e71))
- **sessions:** Purge ended sessions and old session and PAT events ([9b7e92a](https://github.com/sergeyslonimsky/elara/commit/9b7e92aafec9ae9d4e7b82b01349e42f17b792af))

### Bug fixes

- **web:** Resolve oxlint findings ([8c5b139](https://github.com/sergeyslonimsky/elara/commit/8c5b139ce1c00c7ab88ac732677bbd5900ac6ec0))
- **web:** Read the stored theme before the first paint ([6f21337](https://github.com/sergeyslonimsky/elara/commit/6f213375a9e7362de67f2771df22e221b0022073))
- **web:** Open the new-config form empty after editing a config ([e6e43e7](https://github.com/sergeyslonimsky/elara/commit/e6e43e78560bc580a8a0f3cfc01453cdacc4ce74))
- **etcd:** Tighten namespace checks for multi-namespace ranges ([7591477](https://github.com/sergeyslonimsky/elara/commit/7591477c8c755a510c5b2ff0a82d87bb3f70387b))
- **etcd:** Honour NOPUT/NODELETE watch filters ([831094b](https://github.com/sergeyslonimsky/elara/commit/831094b72bf5e55b10274b4cb546b7fd4bd5c43e))
- **etcd:** Return canonical rpctypes errors on the etcd port ([89521a9](https://github.com/sergeyslonimsky/elara/commit/89521a91fedc04b1a0a0ac9b8a4accacddc79de1))
- **etcd:** Cancel a refused watch instead of ending the stream ([65723f7](https://github.com/sergeyslonimsky/elara/commit/65723f7a4691410934182849689bd81624f0631e))
- **storage:** Check every namespace a delete range touches for a lock ([20a8d75](https://github.com/sergeyslonimsky/elara/commit/20a8d7527120f666def158aa4d920a12dcef5174))
- **etcd:** Accept full-keyspace ranges ([e582029](https://github.com/sergeyslonimsky/elara/commit/e5820295596d61c97c957462b204c74382df7b54))
- **etcd:** Let skip-permissions mode write on the etcd port ([b8e5b66](https://github.com/sergeyslonimsky/elara/commit/b8e5b66a5f750bbd771b0c2fab80e064383076a9))
- **domain:** Confine a key range to a namespace only from inside it ([20f6e90](https://github.com/sergeyslonimsky/elara/commit/20f6e9085555d0364064b67f4a5be6f21d436ba2))
- **storage:** Range over etcd keys in etcd order across namespaces ([70a5792](https://github.com/sergeyslonimsky/elara/commit/70a57924ae358192efed4e9e07042253bc51a01c))
- **storage:** Stop a range walk at the end of the range ([d198fab](https://github.com/sergeyslonimsky/elara/commit/d198fab4e9419d295688ffc7c8a70ab4b8a6aad9))
- **domain:** Refuse a NUL byte in an etcd key's namespace ([9957a55](https://github.com/sergeyslonimsky/elara/commit/9957a55ef75c4da65b2b91fb1c1564bd97fe4393))
- **etcd:** Authorize keys as ranges and fail closed at the seam ([03e815f](https://github.com/sergeyslonimsky/elara/commit/03e815fbb79c8c1c03da51af805e3b5f1e998314))
- **storage:** Check a delete range's start lock only when it is confined ([e8fc414](https://github.com/sergeyslonimsky/elara/commit/e8fc4142e570cf41baec2a5ded10d06364ade7e6))
- **etcd:** Blame range_end when it is the bound that does not decode ([7fefeb9](https://github.com/sergeyslonimsky/elara/commit/7fefeb9be60ab4ce638a3debb8e3c0db4fda8c61))
- **etcd:** Release a watch's subscription when the server cancels it ([1976677](https://github.com/sergeyslonimsky/elara/commit/19766774d1f245c50926bdc219ff8d5caa5871e3))
- **auth:** Tighten personal access token issue and admin reset ([8a03312](https://github.com/sergeyslonimsky/elara/commit/8a03312293ea245f124029ccc4b29b621e11f762))
- **web:** Follow server limits when issuing personal access tokens ([7b8c4ed](https://github.com/sergeyslonimsky/elara/commit/7b8c4edf855488a88076742255944f52d7f4e663))
- **etcd:** Refuse compaction to read-only PATs and tolerate addressless peers ([2433328](https://github.com/sergeyslonimsky/elara/commit/24333284bf45a92689c33df128501b4315acca10))
- **authz:** Serialize Casbin cache updates against concurrent checks ([3836063](https://github.com/sergeyslonimsky/elara/commit/38360635c0173fb8c435ee085d7419b642ec08b7))
- **pat:** Build and validate the audit event before writing the PAT ([389018c](https://github.com/sergeyslonimsky/elara/commit/389018cf11c40a1c10fbe3a72ddb92b0d1dc4956))
- **auth:** List session and PAT audit events oldest first ([49a5f6d](https://github.com/sergeyslonimsky/elara/commit/49a5f6d14c51cb50fe09bd0f4cb216e7ba92fe56))
- **auth:** Record the same client IP for sessions and PATs ([b32628c](https://github.com/sergeyslonimsky/elara/commit/b32628ce723178fee5c3e7b3dca19c3dcb63494e))
- **etcd:** Stamp auth read responses with the current revision ([0a17e78](https://github.com/sergeyslonimsky/elara/commit/0a17e7836b13bd507cf73c7ba55dafc56083e18e))
- **etcd:** Answer Range at a past revision from the revision log ([1fa24d0](https://github.com/sergeyslonimsky/elara/commit/1fa24d0d298331337f25bd71d541c91dc2d8f107))
- **etcd:** Reject Range at future and compacted revisions ([0c7753a](https://github.com/sergeyslonimsky/elara/commit/0c7753af28e14ed5ab9b1749209d76dd444b424f))
- **etcd:** Replay watches from the revision log and cancel compacted ones ([7888461](https://github.com/sergeyslonimsky/elara/commit/78884614ccac464faf2d7c1733c34ef8ff9c39d4))
- **etcd:** Fill PrevKv on watch events ([be36e98](https://github.com/sergeyslonimsky/elara/commit/be36e98fb7da12672337ac68cb89703b6e745136))
- **etcd:** Validate Compact against the revision bounds without deleting ([c78f527](https://github.com/sergeyslonimsky/elara/commit/c78f52705e504da17fa2e9fe145ee8073df8e5dc))
- **storage:** Reconcile revision records after a downgrade ([596f6f5](https://github.com/sergeyslonimsky/elara/commit/596f6f5911ea2b31dde8563ae5b91c45a4ef27ce))
- **etcd:** Reject NUL bytes in key paths ([2669372](https://github.com/sergeyslonimsky/elara/commit/2669372dc95f48d911022cfd449a3aea08626e19))
- **etcd:** Check Txn range revisions against the state before the Txn ([e9b52d6](https://github.com/sergeyslonimsky/elara/commit/e9b52d6471cbb54fed917042727fa91e63e2606b))
- **storage:** Refuse values and keys a revision record cannot hold ([e06e51c](https://github.com/sergeyslonimsky/elara/commit/e06e51c6022252c7564f05ff88b77ca8ae132ae1))
- **storage:** Identify changelog keys by their exact bytes ([bda0ed0](https://github.com/sergeyslonimsky/elara/commit/bda0ed08a374d1b690ba92f43579194311736873))
- **storage:** Keep the compacted revision replayable and pruning resumable ([2ca514e](https://github.com/sergeyslonimsky/elara/commit/2ca514e19599345a16efb912f1273133949589ec))
- **etcd:** Find every key of a historical range around NUL bytes ([4cfa1cd](https://github.com/sergeyslonimsky/elara/commit/4cfa1cdbb7d1570a6930049ced752fe709a7306f))
- **storage:** Merge downgrade writes into config history ([de83c46](https://github.com/sergeyslonimsky/elara/commit/de83c46a52905018152f79ec2fda4154d0f45753))
- **bbolt:** Close the transaction value scope when the transaction ends ([4a43022](https://github.com/sergeyslonimsky/elara/commit/4a430224e3e5eccb9cf9e2bee0581054e6829dfa))
- **etcd:** Send the state before the Txn as PrevKv for a repeated key ([863a7d6](https://github.com/sergeyslonimsky/elara/commit/863a7d697e7676562ad6d00a4234ebf6600d1fde))
- **helm:** Accept signed durations for the prune interval ([0ac7df2](https://github.com/sergeyslonimsky/elara/commit/0ac7df27a8a1fb66cdd4665541ace5bd02f48c99))
- **storage:** Keep keys too long for revision records in historical reads ([946a559](https://github.com/sergeyslonimsky/elara/commit/946a559325ef71dd1bbb69b08c009dd5a05ce59b))
- **etcd:** Read every legacy key with NUL bytes in historical ranges ([5340639](https://github.com/sergeyslonimsky/elara/commit/53406391b9eeccccc740f8ea3cb08752c36c7dfd))
- **watch:** Publish the events of concurrent transactions in commit order ([a7c72d7](https://github.com/sergeyslonimsky/elara/commit/a7c72d7013c79e2ddb04a2fedeadb7643f5058df))
- **watch:** Catch a lagging watcher up instead of dropping its events ([40b76a4](https://github.com/sergeyslonimsky/elara/commit/40b76a4f89c7fdf2a86a6abac101d511ef0c91b1))
- **watch:** Cancel a watch whose replay fails and close review gaps ([71bb453](https://github.com/sergeyslonimsky/elara/commit/71bb45360c88699019a8644b7707ea66d198f104))
- **etcd:** Report real database size and version in Maintenance.Status ([507ffdd](https://github.com/sergeyslonimsky/elara/commit/507ffdde83e242ed73f381e707a19e4d90fa0970))
- **api:** Validate pagination bounds in user and group lists ([1ff8f38](https://github.com/sergeyslonimsky/elara/commit/1ff8f38805cb875b659318595b25396cef8b060d))
- **api:** Stop sending panic values to streaming clients ([cc30610](https://github.com/sergeyslonimsky/elara/commit/cc30610cefec3adeef44c2c493bd406c4bc90451))
- **api:** Map Watch setup errors to connect codes ([4c950a1](https://github.com/sergeyslonimsky/elara/commit/4c950a1332f9f2dcb84a9c8bc95c74737a44a777))
- **auth:** Make session revoke idempotent ([32f1044](https://github.com/sergeyslonimsky/elara/commit/32f10447b27f0d67526c9cb3b865238a2adf502a))
- **auth:** Expire sessions at ExpiresAt, not after it ([04f749f](https://github.com/sergeyslonimsky/elara/commit/04f749f478686ce7ae0818997efae88544ef235f))
- **di:** Keep every shutdown error ([3f04e04](https://github.com/sergeyslonimsky/elara/commit/3f04e046dbf47e40e6d1bdef372c665262dfbcdf))
- **etcd:** Report the key's lease in live watch PUT events ([6a0065c](https://github.com/sergeyslonimsky/elara/commit/6a0065cb3f21efa859850271ad349dca850b16eb))
- **etcd:** Return ErrLeaseNotFound for a Put with an unknown lease ([9ef0ae1](https://github.com/sergeyslonimsky/elara/commit/9ef0ae157b3cfd2d5ef45eae8a0be06f5934f888))
- **etcd:** Advertise configured client URLs in MemberList ([e5ecbb8](https://github.com/sergeyslonimsky/elara/commit/e5ecbb854a6847af69fc92672f49a3b5817e2aac))
- **web:** Encode namespaces and config paths in every URL ([0bd7ae9](https://github.com/sergeyslonimsky/elara/commit/0bd7ae96e8259bdd03a9ff05f5a28fbcd938b24a))
- **transfer:** Escape namespace names in export file names ([b3a4ffe](https://github.com/sergeyslonimsky/elara/commit/b3a4ffeefa15c99b1d6fe383a5594e9e26acc768))
- **web:** Check namespace permissions against namespace:<name> ([7556f7b](https://github.com/sergeyslonimsky/elara/commit/7556f7bb93b1103529f70d104e5e705b5c5d656d))
- **etcd:** Send nested txn responses with an empty header ([b8dd617](https://github.com/sergeyslonimsky/elara/commit/b8dd6174b50023eb7d28e375f03e56ef8c343a01))
- **auth:** Expire OIDC state and nonce cookies ([b192d8d](https://github.com/sergeyslonimsky/elara/commit/b192d8d899ba8a7e89f26c26eec3b008aa80c260))
- **sessions:** Hide users the caller cannot manage from the global audit log ([2171d15](https://github.com/sergeyslonimsky/elara/commit/2171d153e72a392e8f5cce33bc2afbba56ffb81f))
- **etcd:** Match etcd's Txn compare semantics for lease and missing values ([4479503](https://github.com/sergeyslonimsky/elara/commit/447950399c6b82d1dd9d548e9dc63f55396a84ee))
- **etcd:** Count a Range before its limit and revision filters ([b3490c8](https://github.com/sergeyslonimsky/elara/commit/b3490c87a73acefc129f9675fe4bbd82f742cb0d))
- **etcd:** Sort a keys_only range by its stored values ([745acb3](https://github.com/sergeyslonimsky/elara/commit/745acb305eace76992b616e5ebf5515d971131c0))
- **etcd:** Keep storage details out of failed KV writes ([e49ee09](https://github.com/sergeyslonimsky/elara/commit/e49ee09409dee9a99d0aafcb14f36628b207c970))
- **etcd:** Refuse a Txn branch that writes one key twice ([163f807](https://github.com/sergeyslonimsky/elara/commit/163f807c01bc1f706c4052b8ccfd55cfa8de9136))
- **etcd:** Match etcd watch IDs, unknown cancels and fragments ([40eb10f](https://github.com/sergeyslonimsky/elara/commit/40eb10f90f3c7cbb8c57698843e0ea71fa575fb7))
- **etcd:** Authorize the exact lease keys revoke deletes and keepalive renews ([b5d0044](https://github.com/sergeyslonimsky/elara/commit/b5d0044e8c7706c34a423d7fe6a90708d1925943))
- **etcd:** End open streams whose credential stops authenticating ([dd7740e](https://github.com/sergeyslonimsky/elara/commit/dd7740e6fbec4b6a650fecf1dbc346a2a122fc5f))
- **webhook:** Reuse connections across delivery bursts ([8098ecd](https://github.com/sergeyslonimsky/elara/commit/8098ecd6d6878a4319bb9fad1193d51a73cf283c))
- **web:** Keep wide tables from stretching the page ([91f8427](https://github.com/sergeyslonimsky/elara/commit/91f84272ac9b259d085cdc2951fab87d55ae6072))
- **web:** Replace native date inputs with a shadcn date picker ([f251556](https://github.com/sergeyslonimsky/elara/commit/f251556c6bae630bc40a578ba0689f1c0638a6d4))

### Performance

- **pat:** Record a busy PAT's use in one write transaction ([b0e14c0](https://github.com/sergeyslonimsky/elara/commit/b0e14c0f75e852e6c984ff18b4ea78a8803b6fbf))
- **etcd:** Admit service tokens through the token usecase ([cb7c621](https://github.com/sergeyslonimsky/elara/commit/cb7c62136d5f7618d4928583d857e99048517217))
- **etcd:** Stream HashKV over the key space instead of loading it ([3dc19b0](https://github.com/sergeyslonimsky/elara/commit/3dc19b0877b94d424ac058b2ab33b50427bda946))
- **storage:** Stop rescanning legacy history on every prune pass ([d78da6a](https://github.com/sergeyslonimsky/elara/commit/d78da6a3b468a87396ff11f42c7898e9e64beff3))
- **etcd:** Skip value copies for keys-only historical reads ([9358cf6](https://github.com/sergeyslonimsky/elara/commit/9358cf68a380b4427342f58e29d133968921321e))

### Refactoring

- **web:** Migrate tables to TanStack Table v9 ([3fe1a47](https://github.com/sergeyslonimsky/elara/commit/3fe1a4760afa5f2c3f5d4b0893bb0e894f4708a6))
- **etcd:** Carry key ranges as domain.KeyRange ([a7eac96](https://github.com/sergeyslonimsky/elara/commit/a7eac96d4232660a2c5cc8d003ccd6aa7741fe91))
- **etcd:** Authorize a Principal through an injected Authorizer ([cff0ca1](https://github.com/sergeyslonimsky/elara/commit/cff0ca1d5b0b0a98e1fb8d162585aa764887efb6))
- **etcd:** Dispatch authorization on a kind-typed domain.Principal ([59d574b](https://github.com/sergeyslonimsky/elara/commit/59d574b92c7c9550f8781ec3e7c7b33cd6ad9674))
- **etcd:** Give KeyRange an explicit kind and parse the wire in the handler ([f4a0bc2](https://github.com/sergeyslonimsky/elara/commit/f4a0bc226aca6aa7e840eb7b6dac3932395fd9c3))
- **authctx:** Stop resolving an etcd principal as a user ([721329d](https://github.com/sergeyslonimsky/elara/commit/721329d1d1b795414f38bfc863dd58b396224801))
- **domain:** Make KeyRange immutable and derive its facts once ([f704643](https://github.com/sergeyslonimsky/elara/commit/f70464346d4ae29138988ea0e931068eae707396))
- **etcd:** Tighten PAT wiring and rules after review ([5067115](https://github.com/sergeyslonimsky/elara/commit/5067115b3c0cef136008a0f014c7bb7f47b81fce))
- **etcd:** Share namespace ranges and grant rules after review ([229475d](https://github.com/sergeyslonimsky/elara/commit/229475d4573f2c6b623f603ab00d28ec22227e54))
- **auth:** Export the repository interfaces of the pats and sessions services ([4d12ec9](https://github.com/sergeyslonimsky/elara/commit/4d12ec95ab7d00717b250e3a1b6e11326d75af3c))
- **domain:** Rename ErrInvalidToken to ErrInvalidCredential ([5dac903](https://github.com/sergeyslonimsky/elara/commit/5dac90359500ad3cd5b3b9a8f2a595822f8aa941))
- **etcd:** Generate maintenance mocks from one source directive ([751d885](https://github.com/sergeyslonimsky/elara/commit/751d88519cbfaedfac7e507a276d1be04b922c8d))
- **authz:** Read namespace names with NamespaceFromResource ([59eb98d](https://github.com/sergeyslonimsky/elara/commit/59eb98d57d107b2417780408598f1ada313bd7f6))
- **etcd:** Take the auth authorizer and the hasher as constructor arguments ([0167da4](https://github.com/sergeyslonimsky/elara/commit/0167da492e983e9e823fa148902d70bcd727c46e))
- **storage:** Drop changelog readers replaced by revision records ([bde6735](https://github.com/sergeyslonimsky/elara/commit/bde673520224a7697d9da73980b2f91d4bd10842))
- **storage:** Simplify prune and range tests ([d41a762](https://github.com/sergeyslonimsky/elara/commit/d41a762ab1621cf0027c1d7c0e04a27f010c9b36))
- **authz:** Give etcd rule sets their typed grant ([9aefc84](https://github.com/sergeyslonimsky/elara/commit/9aefc8444c980e41bb829aa5965ce88c06e8b6d9))
- Return transaction results instead of capturing them ([fed0501](https://github.com/sergeyslonimsky/elara/commit/fed050133a4cde101c1c6a2c30ac4f7420336b0f))
- Share one generic page model across list endpoints ([f04ebdc](https://github.com/sergeyslonimsky/elara/commit/f04ebdc2f1dc3e4abac45bbbbcb98eea5bcc6ddc))
- **storage:** Add a generic bucket collection and use Each ([815fb1e](https://github.com/sergeyslonimsky/elara/commit/815fb1ebc8bba751de28e57486ffa87a1122b9dd))
- **storage:** Share the lock-history writer and key encoding ([9b8f91e](https://github.com/sergeyslonimsky/elara/commit/9b8f91e755fdc32a2d5d46c4de6790d271f2d1b2))
- **pat:** List a user's PATs in a read transaction ([e870cc5](https://github.com/sergeyslonimsky/elara/commit/e870cc58b8199a2a202c3c2c7b26ffa9ad046913))
- **storage:** Share the owner-to-child index ([718a1cc](https://github.com/sergeyslonimsky/elara/commit/718a1cc74f189d3b5761249b239e540f95f2b184))
- Move from sergeyslonimsky/core to eidon-go/core ([4108bb9](https://github.com/sergeyslonimsky/elara/commit/4108bb9eba99c3ad5ef1442b0db97cb13a3c7636))

### Documentation

- **etcd:** List watch event-type filters as supported ([4ed5a44](https://github.com/sergeyslonimsky/elara/commit/4ed5a4471a07b9bf820a6fd3c6146522d2ef5663))
- **etcd:** Document the etcd error mapping ([5b0654e](https://github.com/sergeyslonimsky/elara/commit/5b0654ed73687b930ab805ce632cc1ac32fcd829))
- **etcd:** Describe per-watch cancel on a refused watch ([87b86ad](https://github.com/sergeyslonimsky/elara/commit/87b86ad461fa6396919cab1e8f9b9814d21d809d))
- **etcd:** Document full-keyspace ranges and cross-namespace delete locks ([6b36605](https://github.com/sergeyslonimsky/elara/commit/6b36605054fe0e1a6c55c8faef9b204eb218ef0c))
- **etcd:** Describe the Principal/Authorizer seam and etcd-order ranges ([ec375ea](https://github.com/sergeyslonimsky/elara/commit/ec375ea03d320e83fa5a31914e9b266675befa80))
- **etcd:** Align authorization docs with the Principal/Authorizer seam ([55a8c44](https://github.com/sergeyslonimsky/elara/commit/55a8c4497893be417b1765a2d69fa694cf4ebb81))
- **etcd:** Document NUL-namespace keys and authorization-cancelled watches ([9f5865c](https://github.com/sergeyslonimsky/elara/commit/9f5865c2b2cc0f74b1d238c44a7f9d394964bd23))
- **auth:** Document personal access tokens ([2a3123b](https://github.com/sergeyslonimsky/elara/commit/2a3123b5a68b28ec40fdc028a9773c1321f44b32))
- **auth:** State when PATService is mounted and what revokes a PAT ([80f963b](https://github.com/sergeyslonimsky/elara/commit/80f963b1499811eb9511efc693434438bbe3db81))
- **etcd:** Document personal access tokens on the etcd port ([10e761d](https://github.com/sergeyslonimsky/elara/commit/10e761dedefce5357590555360289d0dead60720))
- **auth:** Link personal access tokens from client auth ([3213d07](https://github.com/sergeyslonimsky/elara/commit/3213d0746226ca7d8223de7fef2495ed25aaf53c))
- **etcd:** Document HashKV, the read-only auth RPCs and superadmin PATs ([093319b](https://github.com/sergeyslonimsky/elara/commit/093319bce786a06ace42314abd68a4dd593e16f0))
- **etcd:** Clarify superadmin-capable credentials and HashKV semantics ([2f06639](https://github.com/sergeyslonimsky/elara/commit/2f0663935a86102c9d24b5f513a70ff7da10d433))
- **etcd:** Note the Casbin read outside the auth view's read transaction ([febceae](https://github.com/sergeyslonimsky/elara/commit/febceaeec140ab2d0d1da2608f206b4ec39d8e8e))
- **storage:** Correct revision-history comments ([bd20d77](https://github.com/sergeyslonimsky/elara/commit/bd20d7799244ac588e451aff2505b74bb443ae62))
- **etcd:** Correct revision bounds, retention and history notes ([cb2b8d1](https://github.com/sergeyslonimsky/elara/commit/cb2b8d1e53c21821850754b7e41020637005afe3))
- **service:** Restore the seedDemo doc comment ([67d651a](https://github.com/sergeyslonimsky/elara/commit/67d651a5472126cf94f74802ea4d6488a2c4b354))
- Describe online backup and restore with etcdctl snapshot ([f9fd918](https://github.com/sergeyslonimsky/elara/commit/f9fd918d7bdd10762e11805322794fb06062b2ad))
- **adr:** Let namespace names follow etcd key segments ([26dfa13](https://github.com/sergeyslonimsky/elara/commit/26dfa13f7bdf1ab0abdd5b3df449741d7b8b77a3))
- **namespace:** Document namespace names and unregistered prefixes ([0e3c3a4](https://github.com/sergeyslonimsky/elara/commit/0e3c3a4a200d0bac28ccc096b771415c63068747))
- **etcd:** Document RangeStream ([adec655](https://github.com/sergeyslonimsky/elara/commit/adec655062eb68e5591a38389f6c948c567aae92))
- **etcd:** Document how a bare namespace key is normalized ([2bc6d71](https://github.com/sergeyslonimsky/elara/commit/2bc6d714e0c23defb1e91fb3c4926b04624c88c7))
- **token:** Say that callers wrap UpdateLastUsed in a transaction ([8d066ac](https://github.com/sergeyslonimsky/elara/commit/8d066accaaf64fb87ba08b5dbf6a17df0179a4d1))

### Testing

- **web:** Cover the config form, client detail and dashboard refresh ([ba96a44](https://github.com/sergeyslonimsky/elara/commit/ba96a44fb6afca6046d227e8005fe82cdcba9401))
- **domain:** Cover KeyRange semantics ([fbbaa28](https://github.com/sergeyslonimsky/elara/commit/fbbaa280a2b1af253442ac81e9c3bda55d81c902))
- **etcd:** Add a differential conformance suite against embedded etcd ([551527a](https://github.com/sergeyslonimsky/elara/commit/551527aff831973fa8c3718dc032810ce1740072))
- **etcd:** Pin conformance differences and widen the etcd suite ([2479bb9](https://github.com/sergeyslonimsky/elara/commit/2479bb94455bb4d95ea521f444d09aa94e4a2933))
- **etcd:** Drop conformance gaps closed by etcd-order ranges ([63fe6f1](https://github.com/sergeyslonimsky/elara/commit/63fe6f18c979fac3a34b4c1fe8bd5db01c504a69))
- **auth:** Cover personal access tokens end to end ([e7ae7ab](https://github.com/sergeyslonimsky/elara/commit/e7ae7ab4b5dd2b332d2b7dd1b03025e9e1c0b2ee))
- **etcd:** Cover personal access tokens on the etcd port ([51cf4a5](https://github.com/sergeyslonimsky/elara/commit/51cf4a5fe56c79be3db1c0204c19846016d9b8e0))
- **etcd:** Cover HashKV, the read-only auth RPCs and superadmin PATs ([0b26923](https://github.com/sergeyslonimsky/elara/commit/0b26923efebd495e7b7a22b2f29fffcea9c4bbff))
- **etcd:** Pin per-call PAT refusals and PATs disabled by config ([09931b4](https://github.com/sergeyslonimsky/elara/commit/09931b473dec8223ba7c45fec578712240e0d266))
- **storage:** Use the longest key the old writer accepted ([c5f3979](https://github.com/sergeyslonimsky/elara/commit/c5f3979c905348a09e10f62ae12d692db4ab8fa4))
- **etcd:** Grant the Txn header test's lease inside its subtest ([1aeac7f](https://github.com/sergeyslonimsky/elara/commit/1aeac7f1e63bb0556476a74e9f8dbf942cf457ae))
- Cover pagination bounds, stream recovery, watch errors and revoke ([6175813](https://github.com/sergeyslonimsky/elara/commit/617581388c3952fa331ab5770ec7e85625178200))
- **bbolt:** Split TestEach into seed, run and assert helpers ([f6e1cf2](https://github.com/sergeyslonimsky/elara/commit/f6e1cf2cb1715a941cae26fecebb62d362e123c0))
- **namespace:** Pin the edges of relaxed namespace names ([c828d73](https://github.com/sergeyslonimsky/elara/commit/c828d739769e1bd6709ae3b60be5ff27d6e6a6b6))
- **etcd:** Compare RangeStream with etcd in the conformance suite ([8f34280](https://github.com/sergeyslonimsky/elara/commit/8f3428084c8487532368c00c5e6bd91ec2a7fccc))

### Build & CI

- **web:** Move the frontend toolchain to Vite+ ([96d36e9](https://github.com/sergeyslonimsky/elara/commit/96d36e9f9566a8b20fe528f8ab8f4e9e29d5c3c3))
- **web:** Update shadcn components to the current registry ([639f27f](https://github.com/sergeyslonimsky/elara/commit/639f27f671d5e3267b2bb43b22622a6ad335c2cd))
- Provision Node and npm through Vite+ in CI and Docker ([ff7e112](https://github.com/sergeyslonimsky/elara/commit/ff7e11283905fbc41a7c6878292a2ff2168df05c))
- Add a make target that runs the demo image locally ([6cdb445](https://github.com/sergeyslonimsky/elara/commit/6cdb445d505282ba339d7407e68ba8f86b23254e))
- Exclude vendored shadcn components from coverage gates ([c086100](https://github.com/sergeyslonimsky/elara/commit/c0861006b1b0651613ed01ec43de16ac9dd65c7a))
- **lint:** Keep internal/domain/domaintest out of production code ([8c9295c](https://github.com/sergeyslonimsky/elara/commit/8c9295ccbcc1a78884dff3f7a9350292c68ec939))
- Pin golangci-lint-action by commit SHA ([1e07499](https://github.com/sergeyslonimsky/elara/commit/1e0749968776bd724133461c608b3a3cbb2b9d74))

**Full diff:** [v0.8.3...v0.9.0](https://github.com/sergeyslonimsky/elara/compare/v0.8.3...v0.9.0)

## [0.8.3](https://github.com/sergeyslonimsky/elara/releases/tag/v0.8.3) — 2026-11-29

### Bug fixes

- **auth:** Allow GetCapabilities during a forced password change ([7790476](https://github.com/sergeyslonimsky/elara/commit/7790476c722652c64c9f3937645ec074b95ab960))
- **clients:** Open transactions for client history reads and retention ([3bde9ce](https://github.com/sergeyslonimsky/elara/commit/3bde9cef6cb896e90981cb36fd2a49cccb7f2f8c))
- **web:** Refresh config views after an import ([278d9cf](https://github.com/sergeyslonimsky/elara/commit/278d9cf57182be4f30a9fb27412fc405a5d0e0f9))

**Full diff:** [v0.8.2...v0.8.3](https://github.com/sergeyslonimsky/elara/compare/v0.8.2...v0.8.3)

## [0.8.2](https://github.com/sergeyslonimsky/elara/releases/tag/v0.8.2) — 2026-11-29

### Bug fixes

- **etcd:** Register the namespace on the first etcd write ([b7f720f](https://github.com/sergeyslonimsky/elara/commit/b7f720f01f7657f0d591a4fb059b6d9c1b38b49d))

**Full diff:** [v0.8.1...v0.8.2](https://github.com/sergeyslonimsky/elara/compare/v0.8.1...v0.8.2)

## [0.8.1](https://github.com/sergeyslonimsky/elara/releases/tag/v0.8.1) — 2026-11-27

### Bug fixes

- **helm:** Advertise the HTTP port as kubernetes.io/h2c ([3456e28](https://github.com/sergeyslonimsky/elara/commit/3456e28bde7e0a89b97eadb141adbbe36ccda623))

**Full diff:** [v0.8.0...v0.8.1](https://github.com/sergeyslonimsky/elara/compare/v0.8.0...v0.8.1)

## [0.8.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.8.0) — 2026-11-27

### Features

- **server:** Serve HTTP/2 over cleartext (h2c) on the HTTP port ([50e4167](https://github.com/sergeyslonimsky/elara/commit/50e416741a06dd89d32d982b5dc662d7a01e0e68))

**Full diff:** [v0.7.0...v0.8.0](https://github.com/sergeyslonimsky/elara/compare/v0.7.0...v0.8.0)

## [0.7.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.7.0) — 2026-11-23

### Features

- **token:** Give service tokens a unique, generated username ([2939583](https://github.com/sergeyslonimsky/elara/commit/2939583883ab37ca299cb95a53fa3e4ee5714db4))
- **etcd:** Log in with a token's username and password ([56c4065](https://github.com/sergeyslonimsky/elara/commit/56c4065ed4f865e05cf1b92890020b7a16ffc504))
- **web:** Create tokens by name prefix and reveal their username ([39a193e](https://github.com/sergeyslonimsky/elara/commit/39a193e84fbe3944724c8381d78cdb9741fc697b))

### Bug fixes

- **token:** Check username uniqueness and write in one transaction ([f1c044d](https://github.com/sergeyslonimsky/elara/commit/f1c044d713488e53e5e31b005844f0af2e86b1db))
- **token:** Search and sort the token list by username ([ce29687](https://github.com/sergeyslonimsky/elara/commit/ce296870501ab0d960bede07439f317a872596e4))

### Documentation

- Describe etcd login with a token username and password ([cc723f0](https://github.com/sergeyslonimsky/elara/commit/cc723f03a07f942b080f1e057bea036f0a7e67ce))
- Note that revocation does not close open Watch streams ([1722c47](https://github.com/sergeyslonimsky/elara/commit/1722c47eb4bf962c434f55ecfd02cb21bdaaaa19))

### Testing

- **token:** Assert the usecase owns the transaction boundary ([30d60a4](https://github.com/sergeyslonimsky/elara/commit/30d60a4f6f6e217aea2bf5f0ec80cc278922febe))

**Full diff:** [v0.6.1...v0.7.0](https://github.com/sergeyslonimsky/elara/compare/v0.6.1...v0.7.0)

## [0.6.1](https://github.com/sergeyslonimsky/elara/releases/tag/v0.6.1) — 2026-11-21

### Features

- **storage:** Add WithReadTx to storage.Manager ([1ee3809](https://github.com/sergeyslonimsky/elara/commit/1ee3809f4659371a984a7d63ec0b0910589b3401))

### Bug fixes

- **ci:** Release the pushed tag, not whichever tag shares its commit ([f901b08](https://github.com/sergeyslonimsky/elara/commit/f901b08df48f06bd312613c93f055322caf63d5d))
- **bbolt:** Refuse WithTx inside a read-only transaction ([f56c7ab](https://github.com/sergeyslonimsky/elara/commit/f56c7ab598a86a81b96eda908519abd049c85556))
- **etcd:** Serve a read-only Txn from one snapshot ([1ea907e](https://github.com/sergeyslonimsky/elara/commit/1ea907ef83a5fa7e9d5bfc3394a9d683893736d6))
- **helm:** Keep volumeClaimTemplates labels stable across chart versions ([4e9fd11](https://github.com/sergeyslonimsky/elara/commit/4e9fd112d5e92194450f6bd55da53a599aad610e))

### Documentation

- Describe atomic, single-snapshot Txn and read-only boundaries ([900d5ab](https://github.com/sergeyslonimsky/elara/commit/900d5abd68746e6cfd99e0870a03db604b71b8a4))

### Testing

- **lease:** Give the keepalive test a margin a CI runner can meet ([0bd7835](https://github.com/sergeyslonimsky/elara/commit/0bd783539f7b32f139932975c10f46b5cd8a1775))

**Full diff:** [v0.6.0...v0.6.1](https://github.com/sergeyslonimsky/elara/compare/v0.6.0...v0.6.1)

## [0.6.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.6.0) — 2026-11-18

### Features

- **etcd:** Make Txn atomic ([560f908](https://github.com/sergeyslonimsky/elara/commit/560f9089b05f22ef22ac27a4c3bb4efacc51bad1))
- **domain:** Add the Lease entity ([4360c57](https://github.com/sergeyslonimsky/elara/commit/4360c5768b730ce2f9bed76283f86796b80cef97))
- **storage:** Add the lease repository ([898ca3a](https://github.com/sergeyslonimsky/elara/commit/898ca3a781ec6b2978db5d5902b9753431c78ecd))
- **etcd:** Carry the lease through the KV write path ([c570bac](https://github.com/sergeyslonimsky/elara/commit/c570bace35fc5178590cd8ad6a8675317ac4ca1b))
- **lease:** Add the lease usecase ([e81b52d](https://github.com/sergeyslonimsky/elara/commit/e81b52d08a16df5b98c52c9610a4435569e66012))
- **etcd:** Register the Lease server ([53263df](https://github.com/sergeyslonimsky/elara/commit/53263dff4b1da54ad7bce824af8ac669bd739433))
- **lease:** Run the expiry sweep ([388e635](https://github.com/sergeyslonimsky/elara/commit/388e6350499ca01ceff595dec9d0558cd67f54a4))

### Bug fixes

- **web:** Name group checkboxes by their visible label ([1f58b94](https://github.com/sergeyslonimsky/elara/commit/1f58b94e8223f9ca6d62d22496fb4f1aaec4e786))
- **etcd:** Sort and filter a Range before applying its limit ([23f0bc7](https://github.com/sergeyslonimsky/elara/commit/23f0bc717dd514312043dc011147ebb9699fa58f))
- **lease:** Publish revoke notifications only after the commit ([8b9c141](https://github.com/sergeyslonimsky/elara/commit/8b9c141cce739be9f4731a9361652f6993264329))

### Performance

- **schemavalidator:** Cache compiled path-pattern globs ([9e2a606](https://github.com/sergeyslonimsky/elara/commit/9e2a606e00961e93dc61cbc7a2af48fa3ebbb976))

### Documentation

- **contributing:** Warn about the two build traps ([28908de](https://github.com/sergeyslonimsky/elara/commit/28908dea73623a3aed018c687b0a91a0be8a14b2))
- **reference:** Record the performance baseline ([46daa2d](https://github.com/sergeyslonimsky/elara/commit/46daa2dcfdf97344b7aff2faf8120ebea4aca925))
- **reference:** Update the baseline after the pattern-cache fix ([fb3ebae](https://github.com/sergeyslonimsky/elara/commit/fb3ebaee2e6d916b810e1c3bb62f80388b57b383))
- **adr:** Record the rule that decides which layer owns a responsibility ([c6fce9b](https://github.com/sergeyslonimsky/elara/commit/c6fce9b829108199fec42962a347fd458922ad1a))
- **agents:** Make the placement rule a hard check for the Go writer ([05a2518](https://github.com/sergeyslonimsky/elara/commit/05a25182c4aee4a1d5a250855d73e355ca64d823))
- **agents:** Fix six stale or self-contradicting instructions ([49a441b](https://github.com/sergeyslonimsky/elara/commit/49a441b91a9df01466c3fba18d02a3d793ea52fb))
- **reference:** Record the atomic-Txn numbers and close the deviation ([240ec54](https://github.com/sergeyslonimsky/elara/commit/240ec54b026da3798ce16a6c5371ce77c429a3a3))
- **adr:** Record the lease expiry model ([60bc347](https://github.com/sergeyslonimsky/elara/commit/60bc347c5b03ea22c03dd21aef1cca7b091030bd))

### Testing

- **domain:** Cover EventType.String and the config pure functions ([e905a84](https://github.com/sergeyslonimsky/elara/commit/e905a84f1bee98c8d49368718ddcd4ce690d6244))
- **bench:** Add the first performance baseline ([8d55ceb](https://github.com/sergeyslonimsky/elara/commit/8d55cebec1f80e6722a6cda2b3fcc4f756ff1a4a))
- **bench:** Give the pattern-matching benchmark distinct patterns ([84ec793](https://github.com/sergeyslonimsky/elara/commit/84ec793f4305eaf0e7aa9831fba526b1bbd3994b))
- **etcd:** Cover the atomic Txn seam ([74db14e](https://github.com/sergeyslonimsky/elara/commit/74db14e49dc0b6f7dab374ea9ff54d7556cb3242))
- **etcd:** Assert a clean Watch exit after cancel ([f1b82a2](https://github.com/sergeyslonimsky/elara/commit/f1b82a267eecc3cb9503f5abd0401226534c9571))
- **etcd:** Wait for the subscription instead of racing the Created ack ([685523c](https://github.com/sergeyslonimsky/elara/commit/685523c173dd0fbfc2cac14281e62a35fa477753))
- **lease:** Run etcd's concurrency recipes against Elara ([caa7355](https://github.com/sergeyslonimsky/elara/commit/caa7355b18cf9d3ba792ba17acb72681ff276a1d))
- **etcd:** Wait for the subscription before pushing watch events ([dbd226f](https://github.com/sergeyslonimsky/elara/commit/dbd226fda289e5085b7c27a0eeeb541e3cb2a25e))
- **lease:** Clear lint findings in the integration suites ([84af865](https://github.com/sergeyslonimsky/elara/commit/84af86562778c79db7956f86dc2e6bffc9d5ba46))

### Build & CI

- **bench:** Compare benchmarks against the base commit on every PR ([ce91670](https://github.com/sergeyslonimsky/elara/commit/ce91670a90175e1edb6776073d4d10d0cee0cbe1))
- Pin golangci-lint and adapt wrapcheck to 2.15 ([942bc7b](https://github.com/sergeyslonimsky/elara/commit/942bc7b4f8051b8d0f96cdc49ef378e7375c50d9))
- Align Node and Go images across Docker and CI ([9419aa1](https://github.com/sergeyslonimsky/elara/commit/9419aa1168e6d9ed3be5a2d42f997d9bc17abec8))
- **web:** Move shadcn to devDependencies ([f150790](https://github.com/sergeyslonimsky/elara/commit/f150790851f3717aa99c057f18db70e80bd24ab0))
- **docs:** Pin Python to 3.14 ([f824cac](https://github.com/sergeyslonimsky/elara/commit/f824cacd3ca6243afca7ad6374faa59f242f6681))

**Full diff:** [v0.5.2...v0.6.0](https://github.com/sergeyslonimsky/elara/compare/v0.5.2...v0.6.0)

## [0.5.2](https://github.com/sergeyslonimsky/elara/releases/tag/v0.5.2) — 2026-09-24

### Bug fixes

- **release:** Stop the chart release taking the "Latest" badge ([c452ca0](https://github.com/sergeyslonimsky/elara/commit/c452ca01b2932aba5e58cf3e30fedc189057f63b))
- **ci:** Authenticate buf-setup-action to avoid shared-runner rate limits ([13abe58](https://github.com/sergeyslonimsky/elara/commit/13abe58d072d3bbe9cee4a1ef2f6372b466c143f))
- **web:** Drop the now-unused @ts-expect-error on the public-sans import ([642cd0b](https://github.com/sergeyslonimsky/elara/commit/642cd0b086e8ad4e133d7a331f1f023810e7cb47))
- **web:** Make package-lock.json regenerable again ([41e5973](https://github.com/sergeyslonimsky/elara/commit/41e5973636ebd18a4ecd4982d722a2a14943292f))

### Refactoring

- **etcdv3:** Use proto getters for request field access ([5b28dc6](https://github.com/sergeyslonimsky/elara/commit/5b28dc625e177b7d6178b7724658aede98b41135))

**Full diff:** [v0.5.1...v0.5.2](https://github.com/sergeyslonimsky/elara/compare/v0.5.1...v0.5.2)

## [0.5.1](https://github.com/sergeyslonimsky/elara/releases/tag/v0.5.1) — 2026-09-23

### Bug fixes

- **release:** Generate release notes with git-cliff ([783106b](https://github.com/sergeyslonimsky/elara/commit/783106b6eae9e64bebc5874c4e6254ebc7625e11))
- **release:** Pin git-cliff-action by commit SHA ([8587c17](https://github.com/sergeyslonimsky/elara/commit/8587c17c64425ac524c4eff9ab255460fe254e5d))
- **release:** Make prerelease tags safe to cut ([00e51f7](https://github.com/sergeyslonimsky/elara/commit/00e51f7c55991349b8c089a0f859afe6ced8bd59))
- **release:** Write generated notes outside the work tree ([976dd6b](https://github.com/sergeyslonimsky/elara/commit/976dd6b1fd98b25e8314ae65924b707f40a1318a))
- **release:** Stop disabling the pipe that reads --release-notes ([bfc37e0](https://github.com/sergeyslonimsky/elara/commit/bfc37e069c0909006ca202dfd6954785b4674fcc))

**Full diff:** [v0.5.0...v0.5.1](https://github.com/sergeyslonimsky/elara/compare/v0.5.0...v0.5.1)

## [0.5.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.5.0) — 2026-09-23

### ⚠ Breaking changes

- **auth:** Elara now refuses to start on two configurations it previously accepted: DANGEROUSLY_SKIP_PERMISSIONS=true together with UI_AUTH_ENABLED=true or CLIENT_AUTH_ENABLED=true, and any UI_AUTH_TYPE value outside oidc / basic-auth / none / empty. Both previously ran with authorization silently disabled.
- **etcd:** Writes through the etcd-compatible gRPC API are now validated against the namespace's JSON Schema. Clients that were writing values which do not satisfy an attached schema will start receiving errors on Put.

### Features

- **cli:** Add `elara version` and stamp build metadata into releases ([58daf2f](https://github.com/sergeyslonimsky/elara/commit/58daf2fb542194026cfba11463e5a267142f79c9))
- **etcd:** Route the KV server through the config usecase ([fc0843d](https://github.com/sergeyslonimsky/elara/commit/fc0843db7c5467cdeb6b89e6aba716bd309e8900))

### Bug fixes

- **auth:** Derive permission-skip from auth type, reject misleading configs ([2ba7cd3](https://github.com/sergeyslonimsky/elara/commit/2ba7cd3903d6f8fd48e4414bf1980f14786d9a62))
- **web:** Correct user-action and route visibility across auth modes ([4b7609a](https://github.com/sergeyslonimsky/elara/commit/4b7609aaedf1847010d493f384ff26cf2b7e24f5))
- **helm:** Drop session values the service never reads ([54942c6](https://github.com/sergeyslonimsky/elara/commit/54942c6852c5f7f2090b0c6ca3786414407a1fba))
- **ci:** Run the integration suites and attribute their coverage ([19b39df](https://github.com/sergeyslonimsky/elara/commit/19b39df7de4126d228b4839353ad310269925019))
- **ci:** Scope workflow permissions to each job ([26ea7c3](https://github.com/sergeyslonimsky/elara/commit/26ea7c3d70df1341a80b54b9f6ce549c992a1d80))

### Refactoring

- **handler:** Extract shared ProtoSortToDomain helper ([fb01717](https://github.com/sergeyslonimsky/elara/commit/fb01717171220d4a2ee08f72f4fd9f090bc4e65c))
- Drop unused domain methods and integration-test helpers ([c9788bd](https://github.com/sergeyslonimsky/elara/commit/c9788bdf5d66662941606648bc3ed30b3b705509))

### Documentation

- Restructure the site into sectioned navigation ([a5e5da8](https://github.com/sergeyslonimsky/elara/commit/a5e5da8400ec605f979a60cb116cd0eee8e851ba))
- Correct claims the etcd and auth changes invalidated ([6408d06](https://github.com/sergeyslonimsky/elara/commit/6408d06fb0349bec7b06b4258a76efde587614f8))
- Document the CLI, close the remaining audit gaps ([ca647d3](https://github.com/sergeyslonimsky/elara/commit/ca647d3667f43ccad44293d162497c6ffc3322d2))

**Full diff:** [v0.4.0...v0.5.0](https://github.com/sergeyslonimsky/elara/compare/v0.4.0...v0.5.0)

## [0.4.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.4.0) — 2026-08-27

### Features

- Support local ~/.elara install (go install / downloadable binaries) ([#106](https://github.com/sergeyslonimsky/elara/pull/106)) ([3551ba3](https://github.com/sergeyslonimsky/elara/commit/3551ba3319f05ac8e9f4aba3f15c924998b1a2c2))

**Full diff:** [v0.3.3...v0.4.0](https://github.com/sergeyslonimsky/elara/compare/v0.3.3...v0.4.0)

## [0.3.3](https://github.com/sergeyslonimsky/elara/releases/tag/v0.3.3) — 2026-08-02

### Bug fixes

- **casbin:** Sync in-memory cache with bbolt on user/group delete ([#79](https://github.com/sergeyslonimsky/elara/pull/79)) ([e89ea75](https://github.com/sergeyslonimsky/elara/commit/e89ea758de667c26a954891105751cdbfa0810d7))
- **ci:** Quote the mkdocs pip install command in docs.yml ([5d10c11](https://github.com/sergeyslonimsky/elara/commit/5d10c11c8d245520eccdccfdff8da817f94d8954))

### Documentation

- **readme:** Add Deploy to Kubernetes section, link Helm chart docs ([20ef65f](https://github.com/sergeyslonimsky/elara/commit/20ef65f171cfe80ba86b73b65486c92de3929628))
- Add Concepts, Authentication, Configuration pages; restructure nav ([#84](https://github.com/sergeyslonimsky/elara/pull/84)) ([b16653e](https://github.com/sergeyslonimsky/elara/commit/b16653e996e3fefbb18b20f30c5ce1f02315b106))

### Testing

- Close SonarCloud coverage gate gap on master ([#78](https://github.com/sergeyslonimsky/elara/pull/78)) ([c65e0c7](https://github.com/sergeyslonimsky/elara/commit/c65e0c72271c62f630f5212d6b58d447cffdba53))

### Other changes

- Watch RBAC fix + capabilities endpoint for gated UI features ([#75](https://github.com/sergeyslonimsky/elara/pull/75)) ([645acde](https://github.com/sergeyslonimsky/elara/commit/645acde1324473e2909fe808c21083f2f530b8e1))
- OSS launch prep — README, ADRs, docs site, demo mode, todo-app example ([#83](https://github.com/sergeyslonimsky/elara/pull/83)) ([7bd8033](https://github.com/sergeyslonimsky/elara/commit/7bd80337d99fd219d4949acbdbb5e32fbc9a384f))

**Full diff:** [v0.3.2...v0.3.3](https://github.com/sergeyslonimsky/elara/compare/v0.3.2...v0.3.3)

## [0.3.2](https://github.com/sergeyslonimsky/elara/releases/tag/v0.3.2) — 2026-06-11

### Bug fixes

- **auth:** Fix oidc auth flow ([04a243e](https://github.com/sergeyslonimsky/elara/commit/04a243e135010db85f2b6202523e6587c83bcfc2))

**Full diff:** [v0.3.1...v0.3.2](https://github.com/sergeyslonimsky/elara/compare/v0.3.1...v0.3.2)

## [0.3.1](https://github.com/sergeyslonimsky/elara/releases/tag/v0.3.1) — 2026-06-10

### Bug fixes

- Fix no-auth error ([07d1ba4](https://github.com/sergeyslonimsky/elara/commit/07d1ba4d8c292c35b149109f9e1dbb524d32777c))
- Fix(auth): make OIDC login work on a fresh bbolt store ([a31adff](https://github.com/sergeyslonimsky/elara/commit/a31adff4ad451cb43b81c2e7dccac04bcee94403))
- **sonar:** Fix some sonar issues, add tests ([c29a680](https://github.com/sergeyslonimsky/elara/commit/c29a68031632ad32893de95b63810e4a1128baf4))
- **codecov:** Ignore codecov on master ([392569e](https://github.com/sergeyslonimsky/elara/commit/392569ed23b26bd0d2b83bacfb432efe6c26d654))

**Full diff:** [v0.3.0...v0.3.1](https://github.com/sergeyslonimsky/elara/compare/v0.3.0...v0.3.1)

## [0.3.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.3.0) — 2026-06-10

### Features

- Add webhook push notifications on config changes ([#38](https://github.com/sergeyslonimsky/elara/pull/38)) ([d305451](https://github.com/sergeyslonimsky/elara/commit/d305451d1796fdeb7502c60dc3f3299732b6887e))
- Add user auth flow ([#42](https://github.com/sergeyslonimsky/elara/pull/42)) ([a8c7007](https://github.com/sergeyslonimsky/elara/commit/a8c7007b301ae5842b516e9a2f6659d62c104e3b))
- **auth:** Implement transitive group permissions ([#54](https://github.com/sergeyslonimsky/elara/pull/54)) ([a2ce422](https://github.com/sergeyslonimsky/elara/commit/a2ce422592afe2b6811488eccb254f9ea270d72a))
- **auth:** Add delete user RPC and support OIDC user creation ([#55](https://github.com/sergeyslonimsky/elara/pull/55)) ([881518f](https://github.com/sergeyslonimsky/elara/commit/881518f73215a42028df20ad6f8b59ef2e152dac))

### Bug fixes

- Add gpg key for helm signing ([#32](https://github.com/sergeyslonimsky/elara/pull/32)) ([49f7a13](https://github.com/sergeyslonimsky/elara/commit/49f7a13a300b0d05ea0b172c71ccbc18ec4464a7))

### Refactoring

- Add contrib docs ([7fa6337](https://github.com/sergeyslonimsky/elara/commit/7fa6337516b56f03ad7b7abe211e21269a13c79a))
- Add tests for frontend ([#39](https://github.com/sergeyslonimsky/elara/pull/39)) ([76167e9](https://github.com/sergeyslonimsky/elara/commit/76167e9cdf3c2fbb2cddf89dbd6eeb5e7f9c12bb))
- Add fe tests v1 ([#40](https://github.com/sergeyslonimsky/elara/pull/40)) ([9325bb0](https://github.com/sergeyslonimsky/elara/commit/9325bb0304c1b3018dc3e6aaf622a2d22d92acdf))
- Add codecov test analysis ([#41](https://github.com/sergeyslonimsky/elara/pull/41)) ([d1b4b0f](https://github.com/sergeyslonimsky/elara/commit/d1b4b0fabea05fee64279185fdbf9cbc0e30b033))

### Documentation

- Update README, add exmaples how to connect using etcd client ([25e15f0](https://github.com/sergeyslonimsky/elara/commit/25e15f046114823e0bb6e842afb261596428b457))
- Add webhooks section to README ([b907c06](https://github.com/sergeyslonimsky/elara/commit/b907c06e94907596506dcb05accee9869cb3e096))
- Add codecov badge ([18694bb](https://github.com/sergeyslonimsky/elara/commit/18694bba128a7f47d9885ecb7c977f90f926cd0b))

### Other changes

- Add Contributor Covenant Code of Conduct ([c8cded1](https://github.com/sergeyslonimsky/elara/commit/c8cded106dc3f675e3a53578f5d18aa1dc7cbcb7))
- Feat user management fe ([#67](https://github.com/sergeyslonimsky/elara/pull/67)) ([07b93ef](https://github.com/sergeyslonimsky/elara/commit/07b93ef34b51e8d8af0d4014f70efd70ca1b56e3))

**Full diff:** [v0.2.0-rc.4...v0.3.0](https://github.com/sergeyslonimsky/elara/compare/v0.2.0-rc.4...v0.3.0)

## [0.2.0-rc.4](https://github.com/sergeyslonimsky/elara/releases/tag/v0.2.0-rc.4) — 2026-04-26

### Bug fixes

- Add helm signing ([773c4ba](https://github.com/sergeyslonimsky/elara/commit/773c4baad00fb43036b2b2893a53e0d25cd85289))
- Add helm signing ([83d9a64](https://github.com/sergeyslonimsky/elara/commit/83d9a646b3162b7cbf631b7cb68cb3b2db67ffd3))

**Full diff:** [v0.2.0-rc.3...v0.2.0-rc.4](https://github.com/sergeyslonimsky/elara/compare/v0.2.0-rc.3...v0.2.0-rc.4)

## [0.2.0-rc.3](https://github.com/sergeyslonimsky/elara/releases/tag/v0.2.0-rc.3) — 2026-04-26

### Bug fixes

- Fix ci docker verion (change to sha) ([7c5e1b3](https://github.com/sergeyslonimsky/elara/commit/7c5e1b3f03498b0d0570023a73caee44747fae29))
- Add helm signing ([#31](https://github.com/sergeyslonimsky/elara/pull/31)) ([4f625bc](https://github.com/sergeyslonimsky/elara/commit/4f625bcf6a52e0c530fbc76c5abcd56b2b713bb7))

**Full diff:** [v0.2.0-rc.2...v0.2.0-rc.3](https://github.com/sergeyslonimsky/elara/compare/v0.2.0-rc.2...v0.2.0-rc.3)

## [0.2.0-rc.2](https://github.com/sergeyslonimsky/elara/releases/tag/v0.2.0-rc.2) — 2026-04-26

### Features

- Add JSON Schema validation for configs ([#29](https://github.com/sergeyslonimsky/elara/pull/29)) ([9a3368a](https://github.com/sergeyslonimsky/elara/commit/9a3368a941b1cd9339de552604eae79682b1310c))

### Bug fixes

- Add docker login to release ci ([f645f3d](https://github.com/sergeyslonimsky/elara/commit/f645f3d09e8e34b0446271e93008c04c399bc433))

### Refactoring

- Refactor frontend structure ([#30](https://github.com/sergeyslonimsky/elara/pull/30)) ([7478ac1](https://github.com/sergeyslonimsky/elara/commit/7478ac114eb1e21ec522718c5809ace7756b2651))

### Build & CI

- Add new ci job for signing helm release ([#22](https://github.com/sergeyslonimsky/elara/pull/22)) ([8e47ce5](https://github.com/sergeyslonimsky/elara/commit/8e47ce59b6ba321ee502cd5598ea1236ced4841e))

**Full diff:** [v0.2.0-rc.0...v0.2.0-rc.2](https://github.com/sergeyslonimsky/elara/compare/v0.2.0-rc.0...v0.2.0-rc.2)

## [0.2.0-rc.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.2.0-rc.0) — 2026-04-22

### Features

- Add config revision diff ([#13](https://github.com/sergeyslonimsky/elara/pull/13)) ([9e8698c](https://github.com/sergeyslonimsky/elara/commit/9e8698c1f2a218612f18e2ea3bb231a69e879252))
- Configs export/import ([#18](https://github.com/sergeyslonimsky/elara/pull/18)) ([0286cf2](https://github.com/sergeyslonimsky/elara/commit/0286cf2cc09ca1e0ab3fa46bde36f1f995a21441))
- Add coonfig/namespace lock/unlock feature. ([#20](https://github.com/sergeyslonimsky/elara/pull/20)) ([5955a1d](https://github.com/sergeyslonimsky/elara/commit/5955a1d43ae7f279803940cbbb0223a1eaaf457b))

### Bug fixes

- Fix logo size ([4b09088](https://github.com/sergeyslonimsky/elara/commit/4b09088922de863c6deea75701f462f5be8616d9))
- Fix: ([f73588a](https://github.com/sergeyslonimsky/elara/commit/f73588a91c0f17873e8ed63a13aad4d4b3e98636))
- Refactor CI process ([#16](https://github.com/sergeyslonimsky/elara/pull/16)) ([44686a8](https://github.com/sergeyslonimsky/elara/commit/44686a8c5d9c08a6615347fdedc1afce3c19930c))

### Refactoring

- Update readme file ([#17](https://github.com/sergeyslonimsky/elara/pull/17)) ([9a0081e](https://github.com/sergeyslonimsky/elara/commit/9a0081e642d73100378fafacce185435c2efcc2b))
- Update CI ([0ec7cc5](https://github.com/sergeyslonimsky/elara/commit/0ec7cc5732ea4fa45fcedd78f9e54da15e0b8953))
- Add config for logger (level, format, noSource) ([#19](https://github.com/sergeyslonimsky/elara/pull/19)) ([93a777d](https://github.com/sergeyslonimsky/elara/commit/93a777d3cc89811eef55b56117c71e76be71ec27))

### Documentation

- Update readme with code quality badges ([55328f3](https://github.com/sergeyslonimsky/elara/commit/55328f3eae31e71c56ba6101c3130fb67258319c))

### Other changes

- Optimize FE part ([#21](https://github.com/sergeyslonimsky/elara/pull/21)) ([edf8e3a](https://github.com/sergeyslonimsky/elara/commit/edf8e3adf7d420260f3bee9d98d2852feb3da7d2))

**Full diff:** [v0.1.0-rc.0...v0.2.0-rc.0](https://github.com/sergeyslonimsky/elara/compare/v0.1.0-rc.0...v0.2.0-rc.0)

## [0.1.0-rc.0](https://github.com/sergeyslonimsky/elara/releases/tag/v0.1.0-rc.0) — 2026-04-18

### Bug fixes

- Setup node and build web code for fixing go vet linter check ([03287d1](https://github.com/sergeyslonimsky/elara/commit/03287d1b6a64b24bc9831f17d2cb6e5dc027d567))

### Other changes

- Init ([e51ad13](https://github.com/sergeyslonimsky/elara/commit/e51ad1301e2b8ce997c3bc28055c979c9c737581))


