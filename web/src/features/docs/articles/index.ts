import type { ComponentType } from "react";
import type { DocArticleId } from "../catalog";
import { AlertsArticle } from "./alerts";
import { ApiAssistants, ApiKeys, ApiScripts } from "./api";
import { Backups, MoveServer, OpenBackupFile, Restore, RestoreByHand } from "./backups";
import {
  AllCommands,
  Troubleshooting,
  Words,
} from "./help";
import { PostgresMoveIn, TableDeleted } from "./moving";
import {
  Credentials,
  PostgresConnect,
  PostgresDatabases,
  PostgresExtensions,
  PostgresRows,
  PostgresSecurity,
  PostgresSlow,
} from "./postgres";
import {
  RedisAclUsers,
  RedisConnect,
  RedisKeys,
  RedisRestart,
} from "./redis";
import {
  Audit,
  DiskSpace,
  ExpertTools,
  FilesSettings,
  FirewallPorts,
  LiveStats,
  Logs,
  ServerHealth,
  Services,
  SshKeys,
  Terminal,
  Updates,
} from "./server";
import {
  ConnectDomain,
  FirstSteps,
  UsingSearch,
  WhatRedgresDoes,
  YourAccount,
} from "./start";

export const articleBodies: Record<DocArticleId, ComponentType> = {
  "what-redgres-does": WhatRedgresDoes,
  "first-steps": FirstSteps,
  "connect-domain": ConnectDomain,
  "using-search": UsingSearch,
  "your-account": YourAccount,
  "postgres-databases": PostgresDatabases,
  "postgres-rows": PostgresRows,
  "postgres-connect": PostgresConnect,
  "postgres-move-in": PostgresMoveIn,
  credentials: Credentials,
  "postgres-security": PostgresSecurity,
  "postgres-extensions": PostgresExtensions,
  "postgres-slow": PostgresSlow,
  "redis-keys": RedisKeys,
  "redis-acl-users": RedisAclUsers,
  "redis-connect": RedisConnect,
  "redis-restart": RedisRestart,
  terminal: Terminal,
  logs: Logs,
  "live-stats": LiveStats,
  services: Services,
  backups: Backups,
  restore: Restore,
  "table-deleted": TableDeleted,
  "move-server": MoveServer,
  "open-backup-file": OpenBackupFile,
  "restore-by-hand": RestoreByHand,
  updates: Updates,
  "files-settings": FilesSettings,
  "firewall-ports": FirewallPorts,
  "ssh-keys": SshKeys,
  alerts: AlertsArticle,
  "server-health": ServerHealth,
  "disk-space": DiskSpace,
  "expert-tools": ExpertTools,
  "api-keys": ApiKeys,
  "api-assistants": ApiAssistants,
  "api-scripts": ApiScripts,
  audit: Audit,
  troubleshooting: Troubleshooting,
  commands: AllCommands,
  glossary: Words,
};
