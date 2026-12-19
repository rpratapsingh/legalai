# The firm's own key, managed only by our company. It is multi-Region from the
# start, because a key cannot be changed to that later. No copy exists outside
# Mumbai until the Hyderabad phase.
resource "aws_kms_key" "firm" {
  description             = "All data of cell ${var.name}"
  multi_region            = true
  enable_key_rotation     = true
  rotation_period_in_days = 365
  deletion_window_in_days = 30
  tags                    = local.tags
  lifecycle { prevent_destroy = true }
}

resource "aws_kms_alias" "firm" {
  name          = "alias/legalai/${var.name}"
  target_key_id = aws_kms_key.firm.key_id
}
