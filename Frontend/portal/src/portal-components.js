import {
  Alert, App, AutoComplete, Avatar, Badge, Button, Card, Checkbox, Col, Collapse,
  ConfigProvider, Descriptions, Divider, Drawer, Dropdown, Empty, Flex, Form, Input,
  InputNumber, Layout, List, Menu, Modal, Pagination, Popconfirm, Popover, Progress,
  Radio, Result, Row, Select, Space, Spin, Statistic, Table, Tabs, Tag, Tooltip, Tour,
} from 'ant-design-vue'

export function installPortalComponents(app) {
  for (const component of [
    Alert, App, AutoComplete, Avatar, Badge, Button, Card, Checkbox, Col, Collapse,
    ConfigProvider, Descriptions, Divider, Drawer, Dropdown, Empty, Flex, Form, Input,
    InputNumber, Layout, List, Menu, Modal, Pagination, Popconfirm, Popover, Progress,
    Radio, Result, Row, Select, Space, Spin, Statistic, Table, Tabs, Tag, Tooltip, Tour,
  ]) app.use(component)
}
