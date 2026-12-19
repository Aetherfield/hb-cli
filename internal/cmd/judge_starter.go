package cmd

// What hb judge init writes: a 判定器 that works, with its tests. Modelled on the
// examples of lafish's judge kit (github.com/LeUKi/hb kit/, MIT, see
// docs/licenses/LAFISH-KIT-LICENSE).

const starterJudgeJS = `// 示例判定器：答对口令领固定金额（单位：分）
// 用 hb judge check 检查并跑测试，通过后用 hb judge deploy 部署。

export const meta = {
  name: "示例口令判定器",
  description: "答对口令即领固定金额，不分大小写",
};

export const params = [
  {
    key: "answer",
    label: "口令答案",
    hint: "不分大小写和全半角",
    type: "text",
    maxLength: 100,
    revealAtEnd: true,
  },
  {
    key: "reward",
    label: "每人奖励",
    type: "money",
    min: 1,
    default: 100,
  },
  {
    key: "tries",
    label: "每人最多试几次",
    type: "integer",
    min: 1,
    max: 20,
    default: 3,
  },
];

export const hongbao = {
  prompt: "请输入口令",
};

export function check(params, hongbao) {
  if (params.reward > hongbao.total) {
    return [{ key: "reward", message: "每人奖励不能大于总奖池" }];
  }
  return [];
}

export function judge(submission, tools) {
  const { input, user } = submission;
  const { answer, reward, tries } = submission.params;
  if (user.attempts >= tries) {
    return { message: "尝试次数已用完" };
  }
  if (tools.text.normalize(input) !== tools.text.normalize(answer)) {
    const left = tries - user.attempts - 1;
    if (left > 0) return { message: ` + "`" + `口令不对，还能再试 ${left} 次` + "`" + ` };
    return { settle: true, message: "口令不对，次数已用完" };
  }
  return {
    add: reward,
    settle: true,
    message: "答对了！",
  };
}
`

const starterTestsJSON = `{
  "params": {
    "answer": "Hello World",
    "reward": 100,
    "tries": 3
  },
  "tests": [
    {
      "name": "答对（忽略大小写）",
      "input": "hello world",
      "expect": {
        "message": "答对了！",
        "settled": 100
      }
    },
    {
      "name": "答错还能再试",
      "input": "wrong",
      "expect": {
        "message": "口令不对，还能再试 2 次",
        "settled": null
      }
    },
    {
      "name": "次数用完",
      "input": "Hello World",
      "user": {
        "attempts": 3
      },
      "expect": {
        "messageIncludes": "已用完",
        "settled": null
      }
    }
  ]
}
`
