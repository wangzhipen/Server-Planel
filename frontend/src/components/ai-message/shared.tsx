// The shapes of structured assistant results and tool results.


export type ToolResult = {
  toolName?: string;
  status?: string;
  time?: string;
  host?: string;
  result?: unknown;
  detail?: unknown;
};

export interface AIEvidence {
  source?: string;
  hostId?: string;
  metric?: string;
  value?: unknown;
  unit?: string;
  collectedAt?: string;
}

export interface AIRecommendation {
  title?: string;
  priority?: string;
  risk?: string;
  readOnly?: boolean;
  requiresConfirmation?: boolean;
  impact?: string;
  steps?: string[];
  rollback?: string;
}

export interface StructuredAIResult {
  summary?: string;
  severity?: string;
  impact?: string;
  facts?: string[];
  evidence?: AIEvidence[];
  causes?: string[];
  checks?: string[];
  recommendations?: AIRecommendation[];
  toolCalls?: ToolResult[];
  rawReport?: string;
}

export interface MarkdownListItem {
  text: string;
  children?: MarkdownListBlock[];
}

export interface MarkdownListBlock {
  kind: "list";
  ordered: boolean;
  items: MarkdownListItem[];
  start?: number;
}

export type MarkdownBlock =
  | { kind: "heading"; level: number; text: string }
  | { kind: "paragraph"; text: string }
  | MarkdownListBlock
  | { kind: "quote"; text: string }
  | { kind: "code"; language: string; text: string }
  | { kind: "table"; headers: string[]; rows: string[][] }
  | { kind: "thematicBreak" };
