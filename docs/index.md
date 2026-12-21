---
layout: page
sidebar: false
aside: false
title: 文档中心
landing:
  title: OpenQZ 文档
  description: 用一个管理台管理 Proxmox VE 和 Hyper-V 云主机。了解如何部署、开通和维护实例，或把已有轻舟业务迁到 OpenQZ。
  actions:
    - { text: 快速安装, link: /getting-started }
    - { text: 了解功能, link: /overview }
  heading: 按任务查找
  groups:
    - title: 部署与接入
      icon: server
      links:
        - [安装主控与初始化, /getting-started]
        - [配对 PVE 或 Hyper-V, /controller-install]
        - [PVE 被控设置, /pve-settings]
        - [Hyper-V 被控设置, /hyperv-settings]
    - title: 镜像与开通
      icon: layers
      links:
        - [填写 meta 和系统指纹, /templates]
        - [制作 Hyper-V 镜像, /templates#hyper-v-独立-vhdx]
        - [制作 PVE 镜像, /templates#pve-独立-qcow2]
        - [开通第一台云主机, /instances]
    - title: 使用与维护
      icon: desktop
      links:
        - [被控控制台图解, /controller-tour]
        - [客户面板和命令行, /console]
        - [网页远程与连接诊断, /remote-access]
        - [升级、恢复与到期策略, /operations]
    - title: 迁移轻舟
      icon: swap
      links:
        - [如何选择迁移方式, /migration]
        - [导入旧库并沿用原被控, /legacy-import]
        - [逐台切换到新控制器, /adoption]
    - title: 财务对接
      icon: link
      links:
        - [配置小黑财务插件, /lightboat]
        - [同步线路和系统镜像, /lightboat#同一个系统如何跨节点识别]
        - [查询异步任务结果, /lightboat-async]
    - title: 参与开发
      icon: code
      links:
        - [搭建开发环境, /development]
        - [打包与发布版本, /release]
        - [维护文档与复用主题, /documentation]
---
<DocsHome />
