// Copy for the month-by-month part of AI usage (plan P-15).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "按月用量与费用（近 6 个月）",
  month: "月份",
  tokens: "Token",
  requests: "请求",
  cost: "费用（估算）",
  unpriced: "{n} 个模型未填单价，未计入",
  note: "费用按当前填写的单价估算，与服务商账单可能有出入。",
};

const en = {
  title: "Usage and cost by month, last 6 months",
  month: "Month",
  tokens: "Tokens",
  requests: "Requests",
  cost: "Cost (est.)",
  unpriced: "{n} models without a price are left out",
  note: "Costs are estimated from the prices entered now; your provider's bill may differ.",
};

definePageMessages("aiUsageMonths", zh, en);
