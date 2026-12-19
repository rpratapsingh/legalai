variable "name" {
  description = "Short name of the cell, such as firm-a. Never a client's name."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,20}$", var.name))
    error_message = "Use 3 to 21 small letters, digits or dashes."
  }
}

variable "environment" {
  type = string
  validation {
    condition     = contains(["staging", "production"], var.environment)
    error_message = "Choose staging or production."
  }
}

variable "cidr" {
  description = "Private address range of this cell. It must not overlap another cell."
  type        = string
  default     = "10.40.0.0/16"
}

variable "kubernetes_version" {
  type = string
}

variable "database" {
  type = object({ engine_version = string, min_acu = number, max_acu = number, backup_days = number })
}

variable "search" {
  type = object({ engine_version = string, instance_type = string, disk_gb = number })
}

variable "cache" {
  type = object({ engine_version = string, node_type = string })
}

variable "certificate_arn" {
  description = "Certificate for the cell's address, in Mumbai."
  type        = string
}

variable "bedrock_resource_arns" {
  description = "The only models this cell may call. Each must be confirmed to run only in India."
  type        = list(string)
  validation {
    condition     = alltrue([for a in var.bedrock_resource_arns : can(regex("^arn:aws:bedrock:(ap-south-1|ap-south-2):", a)) && !strcontains(a, "*")])
    error_message = "Every model must be in Mumbai or Hyderabad and named in full."
  }
}

variable "trash_days" {
  description = "Old file versions are kept this long after deletion. The product's own trash period is separate."
  type        = number
  default     = 30
}
