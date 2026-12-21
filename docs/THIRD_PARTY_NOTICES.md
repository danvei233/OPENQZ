# 第三方许可与来源

OpenQZ 的原创部分采用 [MITNC-1.0](https://github.com/danvei233/OPENQZ/blob/main/LICENSE)。下列上游项目保留各自的许可条款。

## 管理台模板

The administration application is based on a Git checkout of `Whbbit1999/shadcn-vue-admin` under `Frontend/admin`. OpenQZ uses its Vue, shadcn-vue, layout and component implementation for the administration interface.

- Project: [Whbbit1999/shadcn-vue-admin](https://github.com/Whbbit1999/shadcn-vue-admin)
- Copyright: 2024 Whbbit1999
- Upstream license: MIT
- License file: `Frontend/admin/LICENSE`

## MMUI 客户面板

OpenQZ includes MMUI-V2X and LoginUI under `Frontend/portal/src/mmui` and `Frontend/portal/src/mmui-login`. Their public assets are under `Frontend/portal/public`.

- Project: [danvei233/MMUI](https://github.com/danvei233/MMUI)
- Author: 丁薇
- Upstream license: GNU General Public License v3.0 (GPL-3.0)

The copied login page and dashboard use the OpenQZ portal API for sign-in and supported instance operations. The upstream GPL-3.0 license is included at `Frontend/portal/licenses/MMUI-GPL-3.0.txt`.
