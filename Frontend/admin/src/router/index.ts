import { createRouter, createWebHistory } from 'vue-router'

import AdminsPage from '@/pages/AdminsPage.vue'
import AuditLogsPage from '@/pages/AuditLogsPage.vue'
import CatalogPage from '@/pages/CatalogPage.vue'
import CustomersPage from '@/pages/CustomersPage.vue'
import ExpirySettingsPage from '@/pages/ExpirySettingsPage.vue'
import InstancePage from '@/pages/InstancePage.vue'
import InstancesPage from '@/pages/InstancesPage.vue'
import NodeMonitorPage from '@/pages/NodeMonitorPage.vue'
import NodesPage from '@/pages/NodesPage.vue'
import OverviewPage from '@/pages/OverviewPage.vue'
import PermissionCatalogPage from '@/pages/PermissionCatalogPage.vue'
import ResourceCatalogPage from '@/pages/ResourceCatalogPage.vue'
import RolesPage from '@/pages/RolesPage.vue'
import SiteSettingsPage from '@/pages/SiteSettingsPage.vue'
import TasksPage from '@/pages/TasksPage.vue'

const sections = {
  'overview': OverviewPage,
  'instances': InstancesPage,
  'nodes': NodesPage,
  'certificates': () => import('@/pages/CertificatesPage.vue'),
  'customers': CustomersPage,
  'expiry': ExpirySettingsPage,
  'site-settings': SiteSettingsPage,
  'system-update': () => import('@/pages/SystemUpdatePage.vue'),
  'tasks': TasksPage,
  'admins': AdminsPage,
  'audit-logs': AuditLogsPage,
  'roles': RolesPage,
  'permissions': PermissionCatalogPage,
  'images': CatalogPage,
  'products': CatalogPage,
  'areas': ResourceCatalogPage,
  'lines': ResourceCatalogPage,
  'ip-pools': ResourceCatalogPage,
  'public-ips': ResourceCatalogPage,
  'private-ips': ResourceCatalogPage,
  'nat-ips': ResourceCatalogPage,
}

export default createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: '/', redirect: '/overview' },
    ...Object.entries(sections).map(([section, component]) => ({
      path: `/${section}`,
      name: section,
      component,
      meta: { section },
    })),
    { path: '/instance/:id', name: 'instance', component: InstancePage, meta: { section: 'instance' } },
    { path: '/hosts/:id/console', name: 'host-console', component: NodesPage, meta: { section: 'host-console' } },
    { path: '/nodes/:id/monitor', name: 'node-monitor', component: NodeMonitorPage, meta: { section: 'node-monitor' } },
    { path: '/nodes/:id/network-monitor', name: 'node-network-monitor', component: NodeMonitorPage, meta: { section: 'node-network-monitor' } },
    { path: '/:pathMatch(.*)*', redirect: '/overview' },
  ],
})
