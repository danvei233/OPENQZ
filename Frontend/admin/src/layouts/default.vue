<script setup>
import { useMediaQuery } from '@vueuse/core'
import { ChevronDown, CircleUserRound, Cpu, KeyRound, LogOut, Maximize, RefreshCw, Settings2 } from 'lucide-vue-next'

import ThemeButton from '@/components/ThemeButton.vue'
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from '@/components/ui/breadcrumb'
import Button from '@/components/ui/Button.vue'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { SheetClose } from '@/components/ui/sheet'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar'
import WorkTabs from '@/components/WorkTabs.vue'

defineProps({ navigation: Array, currentTab: Object, tabs: Array, activeKey: String, username: String, requestError: String, workspaceNotice: String, site: Object, updateStatus: Object })
const emit = defineEmits(['openSection', 'activate', 'closeTab', 'reorderTab', 'refreshTab', 'closeOtherTabs', 'closeAllTabs', 'manageInstance', 'signOut', 'changePassword', 'clearError', 'clearWorkspaceNotice'])
const mode = defineModel('colorMode', { type: String, required: true })
const mobileSidebar = useMediaQuery('(max-width: 768px)')

async function toggleFullscreen() {
  try {
    if (document.fullscreenElement)
      await document.exitFullscreen()
    else await document.documentElement.requestFullscreen()
  }
  catch {}
}
</script>

<template>
  <SidebarProvider class="app-shell" style="--sidebar-width: 230px; --sidebar-width-icon: 60px">
    <Sidebar collapsible="icon" class="openqz-sidebar">
      <SidebarHeader class="border-b h-[60px] py-1 justify-center">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" :tooltip="site?.title || 'OpenQZ'" @click="emit('openSection', 'overview')">
              <span class="openqz-brand-icon"><img v-if="site?.logo" :src="site.logo" alt="" class="h-full w-full object-contain"><Cpu v-else /></span>
              <span class="openqz-brand-name leading-5" :class="{ 'pb-5': updateStatus }">{{ site?.title || 'OpenQZ' }}</span>
            </SidebarMenuButton>
            <component
              :is="mobileSidebar ? SheetClose : 'button'"
              v-if="updateStatus"
              type="button"
              class="absolute bottom-0.5 left-[47px] right-1 flex h-5 items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground hover:underline group-data-[collapsible=icon]:hidden"
              :title="`系统更新 · 当前版本 ${updateStatus.current}`"
              @click="emit('openSection', 'system-update')"
            >
              <span class="truncate text-xs">{{ updateStatus.current }}</span>
              <span v-if="updateStatus.available" class="flex shrink-0 items-center gap-1 text-xs text-destructive">
                <span aria-hidden="true" class="size-1.5 rounded-full bg-red-500" />发现新版本
              </span>
            </component>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup v-for="group in [...new Set(navigation.map((item) => item.group))]" :key="group">
          <SidebarGroupLabel>{{ group }}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem v-for="item in navigation.filter((entry) => entry.group === group)" :key="item.key">
                <SidebarMenuButton :as="mobileSidebar ? SheetClose : 'button'" :tooltip="item.label" :is-active="currentTab?.section === item.key || (item.key === 'instances' && currentTab?.section === 'instance')" @click="emit('openSection', item.key)">
                  <component :is="item.icon" /><span>{{ item.label }}</span>
                  <span v-if="item.key === 'system-update' && updateStatus?.available" class="absolute right-1 top-1 size-1.5 rounded-full bg-red-500" aria-label="发现新版本" />
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter class="border-t h-14 py-1 group-data-[collapsible=icon]:justify-center">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton :tooltip="`退出 ${username}`" @click="emit('signOut')">
              <LogOut /><span>{{ username }} · 退出登录</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
    </Sidebar>
    <SidebarInset class="main-area min-w-0 max-w-full">
      <header class="topbar">
        <div class="topbar-actions">
          <SidebarTrigger aria-label="折叠菜单" title="折叠菜单" />
          <Breadcrumb v-if="currentTab" class="ml-1 hidden sm:block">
            <BreadcrumbList class="gap-2">
              <BreadcrumbItem>{{ site?.title || 'OpenQZ' }}</BreadcrumbItem>
              <BreadcrumbSeparator />
              <BreadcrumbItem><BreadcrumbPage>{{ currentTab.title }}</BreadcrumbPage></BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
          <Button size="icon-sm" variant="ghost" title="刷新" aria-label="刷新" @click="emit('refreshTab')">
            <RefreshCw />
          </Button>
        </div>
        <div class="topbar-right">
          <Button v-if="currentTab?.section === 'instance'" size="icon-sm" variant="ghost" aria-label="管理实例" title="管理实例" @click="emit('manageInstance')">
            <Settings2 />
          </Button>
          <ThemeButton v-model="mode" />
          <Button size="icon-sm" variant="ghost" aria-label="切换全屏" title="切换全屏" @click="toggleFullscreen">
            <Maximize />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <Button variant="ghost">
                <CircleUserRound />{{ username }}<ChevronDown />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem @select="emit('changePassword')">
                <KeyRound />修改密码
              </DropdownMenuItem>
              <DropdownMenuItem @select="emit('signOut')">
                <LogOut />退出登录
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>
      <WorkTabs
        :tabs="tabs" :active-key="activeKey"
        @activate="emit('activate', $event)" @close="emit('closeTab', $event)"
        @reorder="(key, targetKey) => emit('reorderTab', key, targetKey)"
        @refresh="emit('refreshTab')" @close-others="emit('closeOtherTabs')" @close-all="emit('closeAllTabs')"
      />
      <div v-if="workspaceNotice" class="global-alert" role="status">
        {{ workspaceNotice }}<button type="button" @click="emit('clearWorkspaceNotice')">
          关闭
        </button>
      </div>
      <div v-if="requestError" class="global-alert" role="alert">
        {{ requestError }}<button @click="emit('clearError')">
          关闭
        </button>
      </div>
      <main class="workspace-host">
        <slot />
      </main>
    </SidebarInset>
  </SidebarProvider>
</template>

<style scoped>
.workspace-host {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
</style>
