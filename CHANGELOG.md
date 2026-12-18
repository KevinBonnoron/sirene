# Changelog

## [0.1.0](https://github.com/KevinBonnoron/sirene/compare/v0.0.2...v0.1.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **inference:** upgrade the server and worker together. Reinstall models whose formats changed and reselect them on affected voices.

### Features

* **admin:** a page listing the accounts on the instance ([cf0eaf8](https://github.com/KevinBonnoron/sirene/commit/cf0eaf8035118ef0293f85a57f7c69183fe8791a))
* **admin:** an account can be renamed, disabled and given a new password ([3346095](https://github.com/KevinBonnoron/sirene/commit/33460956ca7f2df2b2b58a08c5e3c71e606e185c))
* **admin:** inference servers page with live cards and per-server generations ([69c2205](https://github.com/KevinBonnoron/sirene/commit/69c2205f9cc26d6d916812b80db0def2cf959453))
* **admin:** invite someone by link ([418e35b](https://github.com/KevinBonnoron/sirene/commit/418e35b7a18db2d645481c354edbbf52148dfae8))
* **admin:** per-server detail page with charts, generations and worker log ([7e67915](https://github.com/KevinBonnoron/sirene/commit/7e67915262046e8afcba980f06b65ad1c05d1f2a))
* **admin:** usage dashboard and a list layout for inference servers ([f0c407a](https://github.com/KevinBonnoron/sirene/commit/f0c407a190be0b296e1526dd1826b624e299864d))
* **api-keys:** revoking a key keeps it in the list ([18c3732](https://github.com/KevinBonnoron/sirene/commit/18c3732e1aa788b51f6e334fe6bc28db3565dd9d))
* **auth:** an admin can close sign-ups on the instance ([f10cdcb](https://github.com/KevinBonnoron/sirene/commit/f10cdcb9c1ffa286ed37849dca184b68714e342f))
* **client:** design tokens, readable tertiary text and selectable accents ([5562d19](https://github.com/KevinBonnoron/sirene/commit/5562d198d297a91c01236c3026b6cb979d03d113))
* **client:** setup wizard, single-origin config and route guards in beforeLoad ([7465d53](https://github.com/KevinBonnoron/sirene/commit/7465d53e8d1dfa796596cacfb2ab8dec6bfda8ca))
* **client:** user menu, profile page and admin section replace settings ([1baca5d](https://github.com/KevinBonnoron/sirene/commit/1baca5dfc6b811289b70f4dbab6aefcd06edf8a4))
* **desktop:** fix dev boot and run Hono in-process ([338d9e2](https://github.com/KevinBonnoron/sirene/commit/338d9e27e00f74a1d4178b3fd597580f523912d3))
* **desktop:** the app opens on the local user and shows its worker getting ready ([#71](https://github.com/KevinBonnoron/sirene/issues/71)) ([857da52](https://github.com/KevinBonnoron/sirene/commit/857da52c673e88fa50787658ba5fc7ad01da36f8)), closes [#51](https://github.com/KevinBonnoron/sirene/issues/51)
* **desktop:** Wails v3 app embedding the server, Python fetched on first run ([71a0680](https://github.com/KevinBonnoron/sirene/commit/71a06806055b7c2d83efce107a4932b57f7da355))
* **inference:** replace OpenAudio S1-mini with Fish Speech S2-Pro ([3110778](https://github.com/KevinBonnoron/sirene/commit/31107780b2b1186f4adcbea51a61f805906de834))
* **inference:** replace Python with a native Go worker ([385f5d4](https://github.com/KevinBonnoron/sirene/commit/385f5d4ebc206fadaa71448c9dae68b0d6ed6172))
* **inference:** the variation seed drives the sampling backends ([95d4b49](https://github.com/KevinBonnoron/sirene/commit/95d4b49cd64b358b21f73b7d39a3ea495e2c2d43))
* **models:** a card lifts under the cursor ([ce2f16a](https://github.com/KevinBonnoron/sirene/commit/ce2f16a052250e14c553643e2875f70ec85e0933))
* **models:** a card per model family, opening on a detail page ([2fab065](https://github.com/KevinBonnoron/sirene/commit/2fab06575cfdf4de10591fc962cd94f3c0af7693))
* **models:** a family separates what is installed from what is left ([98275e9](https://github.com/KevinBonnoron/sirene/commit/98275e97d35badbbb45e384e7be51d48ce0b7050))
* **models:** a worker only receives models whose backend it knows ([1afdf3b](https://github.com/KevinBonnoron/sirene/commit/1afdf3b7a91e21a0da60de917645c14bb92ab6ca))
* **models:** an add card in the grid, and a model can be dropped when no server holds it ([dcc213b](https://github.com/KevinBonnoron/sirene/commit/dcc213b710d4d961a706d6c010416bf842d66f73))
* **models:** coverage gap offers a real install button ([cb5b654](https://github.com/KevinBonnoron/sirene/commit/cb5b654ece5743b2d2c3bb0a1a4f44b7b0fa31f9))
* **models:** custom Piper voices copy between workers instead of hitting Hugging Face ([78450e1](https://github.com/KevinBonnoron/sirene/commit/78450e101840c6f859d4d6a6fcb47ec2fe53f461))
* **models:** fleet sync policy, install where it fits, replicate onto joining servers ([c25bd06](https://github.com/KevinBonnoron/sirene/commit/c25bd06923f92d16b4d58be02aa320b485774f3e))
* **models:** guided model picker, installed-only page and catalog metadata ([486080d](https://github.com/KevinBonnoron/sirene/commit/486080d73a4917d77f555b317f3f4d724cad8df7))
* **models:** replicate when a server comes back online or is enabled ([cc9ec88](https://github.com/KevinBonnoron/sirene/commit/cc9ec884ba9626e7a3a418d86e2d78d3ec73019e))
* **models:** the models page records what you want, not what a worker happens to hold ([1f0e98f](https://github.com/KevinBonnoron/sirene/commit/1f0e98f56155da5e4bfabb8d8848fdafb59aefa4))
* **models:** the type chips sit at the top right of a card ([b6e8946](https://github.com/KevinBonnoron/sirene/commit/b6e894634e93bbc1f0cb42dc7acbbdc307b8de79))
* **models:** tooltip on the recommended star ([c78869b](https://github.com/KevinBonnoron/sirene/commit/c78869b65d84872c9fc39afaec45811f3350d59c))
* remote inference workers register themselves with Sirene ([458769d](https://github.com/KevinBonnoron/sirene/commit/458769dd99acf7aeaeb8e9ed0fb7285fa5916322))
* **server:** rewrite the API in Go on PocketBase as a library ([b15630b](https://github.com/KevinBonnoron/sirene/commit/b15630bc9229d2f4012541890d7a66861cecc692))
* **studio:** a take is heard while it renders ([94985ab](https://github.com/KevinBonnoron/sirene/commit/94985abf7eed426708316bdd85c040aeb1df4c70))
* **studio:** regenerate draws a fresh variation seed ([c2e98a0](https://github.com/KevinBonnoron/sirene/commit/c2e98a0fafbe821773d0be21ac1884daf980d1c8))
* **studio:** the voice picker greys out a voice whose model is out of reach ([66f52cf](https://github.com/KevinBonnoron/sirene/commit/66f52cfcec185cf0b6903be6b2e7cd4b6fb0668c))


### Bug Fixes

* **api:** the model routes stop handing the shared store to every user ([a794476](https://github.com/KevinBonnoron/sirene/commit/a794476a7099ae1c3e2ba0133b7431440c7ba63f))
* **catalog:** the F5-TTS family carries its real name ([f12d1d1](https://github.com/KevinBonnoron/sirene/commit/f12d1d122031bf77bcf4cce6652e3a7be623455f))
* **client:** a dropped stream reconnects by default ([c4be6d4](https://github.com/KevinBonnoron/sirene/commit/c4be6d4e316b9e9bb5bd11043783b8ae12fa0b60)), closes [#58](https://github.com/KevinBonnoron/sirene/issues/58)
* **client:** auth forms show the server's error message ([032d407](https://github.com/KevinBonnoron/sirene/commit/032d40751f06c33b2b0e352f18abce7135631ced))
* **client:** keep the session when the API is briefly unreachable ([4e7e386](https://github.com/KevinBonnoron/sirene/commit/4e7e386251232ac43e774a1ad3fa5d5cdae3a9e0))
* **client:** refetch the installed models once per change ping ([1b10b24](https://github.com/KevinBonnoron/sirene/commit/1b10b24cc311aa86d4478135a2c337cee66c2e88))
* **client:** the event stream survives a navigation ([9d09a12](https://github.com/KevinBonnoron/sirene/commit/9d09a129096db7938c26d1fd943a5b2527352983))
* **desktop:** the worker uses the accelerator the machine has ([#70](https://github.com/KevinBonnoron/sirene/issues/70)) ([3b3fb50](https://github.com/KevinBonnoron/sirene/commit/3b3fb500074b6851fa4498d05e135bfb35c6c38b)), closes [#50](https://github.com/KevinBonnoron/sirene/issues/50)
* **desktop:** use the release version in standalone builds and Windows product metadata ([f93f1ac](https://github.com/KevinBonnoron/sirene/commit/f93f1ac70e70adabcb5a6927301c80e8f33557e0))
* **dev:** the worker stops installing backend dependencies into .venv ([3c410f0](https://github.com/KevinBonnoron/sirene/commit/3c410f0b8de9c7ce4afc941574581b8383d5a12b))
* **inference:** a backend that fails to load answers the stream route with its reason ([b983502](https://github.com/KevinBonnoron/sirene/commit/b983502288a02668c5c9784ada8e6e3350b5456f))
* **inference:** a model being generated on is never evicted ([4dfa17b](https://github.com/KevinBonnoron/sirene/commit/4dfa17b80b912dcfa3b06b49f62c0f62dd19846c))
* **inference:** Fish Speech refuses CPU, needs the reference transcript and a real 2.0 install ([69c2940](https://github.com/KevinBonnoron/sirene/commit/69c294006b91960b501b1377a7144fd7739bd001))
* **inference:** keep the reference transcript aligned with the concatenated clip ([66f71e8](https://github.com/KevinBonnoron/sirene/commit/66f71e858189f98796832c7d5600f0993e07b580))
* **inference:** keep transformers below 5 ([8252251](https://github.com/KevinBonnoron/sirene/commit/82522516f9ea0d21a49abcd947aa8aad9ddc9193))
* **inference:** one dependency install at a time, and replace what is already in PACKAGES_DIR ([0d67dfd](https://github.com/KevinBonnoron/sirene/commit/0d67dfdfef142516cb0a183f8f35e174be7a275b))
* **inference:** qwen and chatterbox stop claiming a streaming they lack ([40c301b](https://github.com/KevinBonnoron/sirene/commit/40c301bfdbd8bf446f9201e36c62d5b59ff2d19f))
* **inference:** restore model downloads, voice generation and Whisper transcription ([#76](https://github.com/KevinBonnoron/sirene/issues/76)) ([aacb0f6](https://github.com/KevinBonnoron/sirene/commit/aacb0f63621be74cabcf9615f35b93ded76eb347))
* **inference:** surface the worker's reason on 4xx upstream errors ([c7b3a3f](https://github.com/KevinBonnoron/sirene/commit/c7b3a3fe355f7998c695a1596d0c0d95e7f91bc9))
* **inference:** worker log keeps the traceback of logged exceptions ([6bedc97](https://github.com/KevinBonnoron/sirene/commit/6bedc977250232685d4508b86d31795c2252dd4e))
* **models:** a card names its family, and says where a variant is installed ([0f09e4e](https://github.com/KevinBonnoron/sirene/commit/0f09e4efec4f2fb8a7d02bb16da76349c4bd5b0b))
* **models:** an empty directory stops counting as an installed model ([17df0ed](https://github.com/KevinBonnoron/sirene/commit/17df0edacfc36f7c96299fe6c4b0b1925e79c85e))
* **models:** the catalogue goes stale when the stream says so, not on a timer ([0284f59](https://github.com/KevinBonnoron/sirene/commit/0284f592896cf2e916c83b0e90a8471196b42d17))
* **models:** the variant rows line up ([78ef624](https://github.com/KevinBonnoron/sirene/commit/78ef624cdf60cd8255de2a04ac9b88835a9a8cea))
* **nav:** a section stays highlighted on its detail pages ([07a6baf](https://github.com/KevinBonnoron/sirene/commit/07a6baf658201bb4b78240bca88aeb14406a3630))
* **studio:** a cloud take plays once its file lands ([4cadb97](https://github.com/KevinBonnoron/sirene/commit/4cadb97e411dd6c73751019fe3f87e855331168a)), closes [#60](https://github.com/KevinBonnoron/sirene/issues/60)
* **studio:** pitch, speed and the variation seed reach every take ([fbe22c1](https://github.com/KevinBonnoron/sirene/commit/fbe22c1dd4484ea081b93c2268903e2174acd5c1))
* **users:** an account always carries a role ([fd06679](https://github.com/KevinBonnoron/sirene/commit/fd066799287aece84f64c3ab1da60bcb219cfff8))
* **voices:** the add button says what it adds, and looks like the primary action ([d71b16f](https://github.com/KevinBonnoron/sirene/commit/d71b16f512f22e0d8560c880c5a392506a67b6be))


### Performance Improvements

* **inference:** a worker generates more than one take at a time ([a34a54c](https://github.com/KevinBonnoron/sirene/commit/a34a54cfb86f974b6295df3569ef23206820f322)), closes [#52](https://github.com/KevinBonnoron/sirene/issues/52)
