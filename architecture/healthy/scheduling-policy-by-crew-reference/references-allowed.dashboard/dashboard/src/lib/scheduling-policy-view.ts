// A Crew page shows the policy it names, a name it reads from the Crew's own spec.
export const policyNameOf = (crew: { spec?: { schedulingPolicyRef?: string } }) => crew.spec?.schedulingPolicyRef ?? null;
