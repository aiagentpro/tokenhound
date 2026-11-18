resource "aws_ssm_parameter" "llm_key" {
  name  = "/app/llm/key"
  type  = "SecureString"
  value = "{{key}}"
}

resource "random_id" "suffix" {
  keepers = {
    seed = "{{decoy:uuid}}"
  }
  byte_length = 4
}
