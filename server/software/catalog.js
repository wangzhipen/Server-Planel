'use strict';

const SOFTWARE_CATALOG = [
  {
    id: 'apache', name: 'Apache HTTP Server', icon: '🌐', category: 'Web 服务',
    description: '成熟稳定的开源 Web 服务器，适用于 LAMP/LAPP 架构。',
    defaultVersion: 'system', versions: ['system', '2.4'], service: 'httpd', website: 'https://httpd.apache.org/',
  },
  {
    id: 'php', name: 'PHP', icon: '🐘', category: '运行环境',
    description: '常用 Web 开发运行环境，包含 CLI、FPM 与数据库扩展。',
    defaultVersion: 'system', versions: ['system', '8.5', '8.4', '8.3', '8.2', '7.4'],
    service: 'php-fpm', website: 'https://www.php.net/',
  },
  {
    id: 'java', name: 'OpenJDK', icon: '☕', category: '运行环境',
    description: 'OpenJDK 长期支持版本，适用于 Java 服务端应用。',
    defaultVersion: 'system', versions: ['system', '25', '24', '21', '17', '11', '8'],
    website: 'https://openjdk.org/',
    officialFallback: { provider: 'Eclipse Adoptium', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'python', name: 'Python', icon: '🐍', category: '运行环境',
    description: 'Python 解释器、pip 与虚拟环境支持。',
    defaultVersion: 'system', versions: ['system', '3.14', '3.13', '3.12', '3.11', '3.10'],
    website: 'https://www.python.org/',
  },
  {
    id: 'nodejs', name: 'Node.js', icon: '⬢', category: '运行环境',
    description: 'Node.js JavaScript 运行时与 npm。',
    defaultVersion: 'system', versions: ['system', '26', '24', '22', '20', '18'],
    website: 'https://nodejs.org/',
    officialFallback: { provider: 'nodejs.org', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'nginx', name: 'Nginx', icon: '🌐', category: 'Web 服务',
    description: '高性能 Web 服务器与反向代理。',
    defaultVersion: 'system', versions: ['system', '1.31', '1.30', '1.28', '1.26', '1.24'],
    service: 'nginx', website: 'https://nginx.org/',
    officialFallback: { provider: 'nginx.org', type: 'signed-repository', architectures: ['amd64', 'arm64'], packageManagers: ['dnf', 'yum'] },
  },
  {
    id: 'tomcat', name: 'Apache Tomcat', icon: '🐈', category: 'Web 服务',
    description: 'Jakarta Servlet、JSP 与 WebSocket 容器。',
    defaultVersion: 'system', versions: ['system', '11.0', '10.1', '9.0', '8.5'],
    service: 'tomcat', website: 'https://tomcat.apache.org/',
    officialFallback: { provider: 'Apache', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'mysql', name: 'MySQL', icon: '🐬', category: '数据库',
    description: '主流开源关系型数据库。',
    defaultVersion: 'system', versions: ['system', '9.7', '9.6', '9.5', '8.4', '8.0', '5.7'],
    service: 'mysql', website: 'https://www.mysql.com/',
    officialFallback: { provider: 'MySQL Community', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'], requires: ['glibc>=2.28'] },
  },
  {
    id: 'postgresql', name: 'PostgreSQL', icon: '🐘', category: '数据库',
    description: '功能完整的开源对象关系型数据库。',
    defaultVersion: 'system', versions: ['system', '18', '17', '16', '15', '14'],
    service: 'postgresql', website: 'https://www.postgresql.org/',
  },
  {
    id: 'mongodb', name: 'MongoDB', icon: '🍃', category: '数据库',
    description: '面向文档的分布式数据库。',
    defaultVersion: 'system', versions: ['system', '8.3', '8.2', '8.0', '7.0', '6.0'],
    service: 'mongod', website: 'https://www.mongodb.com/',
  },
  {
    id: 'redis', name: 'Redis', icon: '🔴', category: '缓存',
    description: '高性能内存数据存储、缓存与消息代理。',
    defaultVersion: 'system', versions: ['system', '8.8', '8.6', '8.4', '8.2', '8.0', '7.4', '7.2', '6.2'],
    service: 'redis', website: 'https://redis.io/',
  },
  {
    id: 'memcached', name: 'Memcached', icon: '🧊', category: '缓存',
    description: '轻量级分布式内存对象缓存。',
    defaultVersion: 'system', versions: ['system', '1.6', '1.5', '1.4'],
    service: 'memcached', website: 'https://memcached.org/',
  },
  {
    id: 'rabbitmq', name: 'RabbitMQ', icon: '🐇', category: '消息与中间件',
    description: '支持 AMQP 的开源消息队列。',
    defaultVersion: 'system', versions: ['system', '4.3', '4.2', '4.1', '4.0', '3.13'],
    service: 'rabbitmq-server', website: 'https://www.rabbitmq.com/',
  },
  {
    id: 'kafka', name: 'Apache Kafka', icon: '📨', category: '消息与中间件',
    description: '分布式事件流平台。',
    defaultVersion: 'system', versions: ['system', '4.3', '4.2', '4.1', '4.0', '3.9'],
    website: 'https://kafka.apache.org/',
    officialFallback: { provider: 'Apache Kafka', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'zookeeper', name: 'Apache ZooKeeper', icon: '🦒', category: '消息与中间件',
    description: '分布式协调与配置服务。',
    defaultVersion: 'system', versions: ['system', '3.9', '3.8', '3.7'],
    website: 'https://zookeeper.apache.org/',
    officialFallback: { provider: 'Apache ZooKeeper', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'elasticsearch', name: 'Elasticsearch', icon: '🔎', category: '搜索与分析',
    description: '分布式搜索与分析引擎。',
    defaultVersion: 'system', versions: ['system', '9.5', '9.4', '9.0', '8.17', '7.17'],
    service: 'elasticsearch', website: 'https://www.elastic.co/elasticsearch',
    officialFallback: { provider: 'Elastic', type: 'binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
  {
    id: 'docker', name: 'Docker Engine', icon: '🐳', category: '基础工具',
    description: '容器运行时与构建工具。',
    defaultVersion: 'system', versions: ['system', '28', '27', '26', '25', '24'],
    service: 'docker', website: 'https://www.docker.com/',
    officialFallback: { provider: 'Docker', type: 'static-binary', architectures: ['amd64', 'arm64'], excludes: ['alpine'] },
  },
];

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function listSoftware() {
  return clone(SOFTWARE_CATALOG);
}

function getSoftware(id) {
  const software = SOFTWARE_CATALOG.find(item => item.id === id);
  return software ? clone(software) : null;
}

module.exports = { listSoftware, getSoftware };
