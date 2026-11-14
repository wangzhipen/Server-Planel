// Why the reasoning levels are greyed out before a model has been tested.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "reasoningPicker",
  { untested: "这个模型还没检测过推理能力，档位暂时不能选；默认按回答模式自动调整。点下方「检测推理能力」后可选择通过检测的档位。" },
  { untested: "This model's reasoning support has not been tested, so levels cannot be picked yet; by default it follows the answer mode. Test it below to pick a verified level." },
);
