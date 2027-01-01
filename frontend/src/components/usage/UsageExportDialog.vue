<template>
  <BaseDialog :show="show" :title="t('usage.exportCenter.title')" width="wide" @close="handleClose">
    <div class="space-y-5">
      <!-- 1. 导出时间范围 & 筛选范围（弹窗内独立可编辑，不改动外部页面筛选） -->
      <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60">
        <!-- 时间范围 -->
        <div>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span class="text-xs font-semibold uppercase tracking-wide text-gray-700 dark:text-gray-200">
                {{ t('usage.exportCenter.timeRangeTitle') }}
              </span>
              <span class="hidden text-[11px] text-gray-400 sm:inline dark:text-gray-500">
                {{ t('usage.exportCenter.scopeIndependentHint') }}
              </span>
            </div>
            <span
              class="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
              :class="
                dateValidationError
                  ? 'bg-rose-100 text-rose-700 dark:bg-rose-500/20 dark:text-rose-300'
                  : 'bg-primary-100/80 text-primary-700 dark:bg-primary-500/20 dark:text-primary-300'
              "
            >
              <template v-if="selectedDays > 0">
                {{ t('usage.exportCenter.daysSummary', { days: selectedDays, max: maxRangeDays }) }}
              </template>
              <template v-else>
                {{ t('usage.exportCenter.invalidDateRange') }}
              </template>
            </span>
          </div>

          <!-- 快捷时间预设 -->
          <div class="mt-2.5 flex flex-wrap gap-1.5">
            <button
              v-for="preset in datePresets"
              :key="preset.key"
              type="button"
              :data-testid="`export-preset-${preset.key}`"
              class="rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors"
              :class="
                isPresetActive(preset)
                  ? 'border-primary-500 bg-primary-600 text-white dark:border-primary-400 dark:bg-primary-500'
                  : 'border-gray-200 bg-white text-gray-700 hover:border-gray-300 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:bg-dark-700'
              "
              @click="applyDatePreset(preset)"
            >
              {{ preset.label }}
            </button>
          </div>

          <!-- 自定义起止日期输入 -->
          <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-[1fr_auto_1fr] sm:items-end">
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('dates.startDate') }}
              </label>
              <input
                v-model="localStartDate"
                data-testid="export-start-date"
                type="date"
                :max="localEndDate || tomorrowStr"
                class="input w-full dark:[color-scheme:dark]"
              />
            </div>
            <div class="hidden pb-2.5 text-center text-xs font-medium text-gray-400 sm:block">~</div>
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('dates.endDate') }}
              </label>
              <input
                v-model="localEndDate"
                data-testid="export-end-date"
                type="date"
                :min="localStartDate"
                :max="tomorrowStr"
                class="input w-full dark:[color-scheme:dark]"
              />
            </div>
          </div>

          <!-- 日期范围校验提示 -->
          <div
            v-if="dateValidationError"
            class="mt-2.5 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-300"
          >
            <span>{{ dateValidationError }}</span>
            <div v-if="selectedDays > maxRangeDays" class="flex items-center gap-2">
              <button
                type="button"
                class="rounded-md bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700"
                @click="applyLastNDays(clampQuickDays)"
              >
                {{ t('usage.exportCenter.shortenToMaxDays', { days: clampQuickDays }) }}
              </button>
              <button
                v-if="exportType === 'detail' && selectedDays <= summaryMaxRangeDays"
                type="button"
                class="rounded-md border border-rose-300 bg-white px-2 py-1 text-[11px] font-medium text-rose-700 hover:bg-rose-50 dark:border-rose-400/40 dark:bg-dark-800 dark:text-rose-200"
                @click="exportType = 'summary'"
              >
                {{ t('usage.exportCenter.switchToSummary') }}
              </button>
            </div>
          </div>
        </div>

        <!-- 分割线 -->
        <div class="my-4 border-t border-gray-200/80 dark:border-dark-700"></div>

        <!-- 导出范围筛选 -->
        <div>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs font-semibold uppercase tracking-wide text-gray-700 dark:text-gray-200">
              {{ t('usage.exportCenter.scopeFiltersTitle') }}
            </span>
            <div class="flex flex-wrap items-center gap-2">
              <button
                v-if="hasAnyFilter"
                type="button"
                data-testid="export-clear-filters"
                class="text-xs font-medium text-rose-600 hover:text-rose-700 dark:text-rose-400 dark:hover:text-rose-300"
                @click="clearAllFilters"
              >
                {{ t('usage.exportCenter.clearFilters') }}
              </button>
              <button
                v-if="isModifiedFromPage"
                type="button"
                data-testid="export-restore-page"
                class="text-xs font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
                @click="syncFromProps"
              >
                {{ t('usage.exportCenter.restorePageFilters') }}
              </button>
              <button
                type="button"
                data-testid="export-toggle-advanced"
                class="inline-flex items-center gap-1 rounded-md border border-gray-200 bg-white px-2 py-1 text-xs font-medium text-gray-600 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300 dark:hover:bg-dark-700"
                @click="showAdvancedFilters = !showAdvancedFilters"
              >
                <span>
                  {{ showAdvancedFilters ? t('usage.exportCenter.hideMoreFilters') : t('usage.exportCenter.moreFilters') }}
                </span>
                <span
                  v-if="advancedFilterCount > 0"
                  class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary-600 px-1 text-[10px] font-semibold text-white"
                >
                  {{ advancedFilterCount }}
                </span>
              </button>
            </div>
          </div>

          <!-- 管理端核心筛选 -->
          <div v-if="scope === 'admin'" class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <!-- 用户搜索 -->
            <div ref="userSearchRef" class="relative">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.userFilter') }}
              </label>
              <div class="relative">
                <input
                  v-model="userKeyword"
                  data-testid="export-user-search"
                  type="text"
                  class="input w-full pr-8"
                  :placeholder="t('admin.usage.searchUserPlaceholder')"
                  @input="debounceUserSearch"
                  @focus="showUserDropdown = true"
                />
                <button
                  v-if="localFilters.user_id || userKeyword"
                  type="button"
                  class="absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
                  aria-label="Clear user filter"
                  @click="clearUser"
                >
                  ✕
                </button>
              </div>
              <div
                v-if="showUserDropdown && (userResults.length > 0 || userKeyword.trim())"
                class="absolute z-50 mt-1 max-h-52 w-full overflow-auto rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-600 dark:bg-dark-800"
              >
                <button
                  v-for="u in userResults"
                  :key="u.id"
                  type="button"
                  class="flex w-full items-center justify-between px-3 py-2 text-left text-xs text-gray-800 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-dark-700"
                  @click="selectUser(u)"
                >
                  <span class="truncate">
                    {{ u.email }}
                    <span v-if="u.deleted" class="ml-1 text-[11px] text-gray-400">
                      （{{ t('admin.usage.userDeletedBadge') }}）
                    </span>
                  </span>
                  <span class="ml-2 shrink-0 text-[11px] text-gray-400">#{{ u.id }}</span>
                </button>
                <div
                  v-if="userResults.length === 0 && userKeyword.trim()"
                  class="px-3 py-2 text-xs text-gray-400"
                >
                  {{ t('common.noData') }}
                </div>
              </div>
            </div>

            <!-- API Key 搜索 -->
            <div ref="apiKeySearchRef" class="relative">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.apiKeyFilter') }}
              </label>
              <div class="relative">
                <input
                  v-model="apiKeyKeyword"
                  data-testid="export-apikey-search"
                  type="text"
                  class="input w-full pr-8"
                  :placeholder="t('admin.usage.searchApiKeyPlaceholder')"
                  @input="debounceApiKeySearch"
                  @focus="onApiKeyFocus"
                />
                <button
                  v-if="localFilters.api_key_id || apiKeyKeyword"
                  type="button"
                  class="absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
                  aria-label="Clear API key filter"
                  @click="clearApiKey"
                >
                  ✕
                </button>
              </div>
              <div
                v-if="showApiKeyDropdown && apiKeyResults.length > 0"
                class="absolute z-50 mt-1 max-h-52 w-full overflow-auto rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-600 dark:bg-dark-800"
              >
                <button
                  v-for="k in apiKeyResults"
                  :key="k.id"
                  type="button"
                  class="flex w-full items-center justify-between px-3 py-2 text-left text-xs text-gray-800 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-dark-700"
                  @click="selectApiKey(k)"
                >
                  <span class="truncate">{{ k.name || `#${k.id}` }}</span>
                  <span class="ml-2 shrink-0 text-[11px] text-gray-400">#{{ k.id }}</span>
                </button>
              </div>
            </div>

            <!-- 分组 -->
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.group') }}
              </label>
              <Select
                v-model="localFilters.group_id"
                :options="resolvedGroupOptions"
                searchable
                clearable
              />
            </div>

            <!-- 模型 -->
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.model') }}
              </label>
              <Select
                v-model="localFilters.model"
                :options="resolvedModelOptions"
                searchable
                creatable
                clearable
              />
            </div>

            <!-- 上游账号搜索 -->
            <div ref="accountSearchRef" class="relative">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.account') }}
              </label>
              <div class="relative">
                <input
                  v-model="accountKeyword"
                  data-testid="export-account-search"
                  type="text"
                  class="input w-full pr-8"
                  :placeholder="t('admin.usage.searchAccountPlaceholder')"
                  @input="debounceAccountSearch"
                  @focus="showAccountDropdown = true"
                />
                <button
                  v-if="localFilters.account_id || accountKeyword"
                  type="button"
                  class="absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
                  aria-label="Clear account filter"
                  @click="clearAccount"
                >
                  ✕
                </button>
              </div>
              <div
                v-if="showAccountDropdown && (accountResults.length > 0 || accountKeyword.trim())"
                class="absolute z-50 mt-1 max-h-52 w-full overflow-auto rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-600 dark:bg-dark-800"
              >
                <button
                  v-for="a in accountResults"
                  :key="a.id"
                  type="button"
                  class="flex w-full items-center justify-between px-3 py-2 text-left text-xs text-gray-800 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-dark-700"
                  @click="selectAccount(a)"
                >
                  <span class="truncate">{{ a.name }}</span>
                  <span class="ml-2 shrink-0 text-[11px] text-gray-400">#{{ a.id }}</span>
                </button>
                <div
                  v-if="accountResults.length === 0 && accountKeyword.trim()"
                  class="px-3 py-2 text-xs text-gray-400"
                >
                  {{ t('common.noData') }}
                </div>
              </div>
            </div>
          </div>

          <!-- 普通用户端核心筛选 -->
          <div v-else class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.apiKeyFilter') }}
              </label>
              <Select
                v-model="localFilters.api_key_id"
                :options="resolvedUserApiKeyOptions"
                searchable
                clearable
              />
            </div>
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.group') }}
              </label>
              <Select
                v-model="localFilters.group_id"
                :options="resolvedGroupOptions"
                searchable
                clearable
              />
            </div>
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.model') }}
              </label>
              <Select
                v-model="localFilters.model"
                :options="resolvedModelOptions"
                searchable
                creatable
                clearable
              />
            </div>
          </div>

          <!-- 展开的高级筛选（管理端 & 用户端按权限显示） -->
          <div
            v-if="showAdvancedFilters"
            class="mt-3 grid grid-cols-1 gap-3 border-t border-dashed border-gray-200 pt-3 sm:grid-cols-2 lg:grid-cols-3 dark:border-dark-700"
          >
            <!-- 请求类型 -->
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.type') }}
              </label>
              <Select v-model="localFilters.request_type" :options="requestTypeOptions" />
            </div>

            <!-- 计费类型 -->
            <div v-if="scope === 'admin' || subscriptionEnabled">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.billingType') }}
              </label>
              <Select v-model="localFilters.billing_type" :options="billingTypeOptions" />
            </div>

            <!-- 计费模式 -->
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.usage.billingMode') }}
              </label>
              <Select v-model="localFilters.billing_mode" :options="billingModeOptions" />
            </div>

            <!-- 原生压缩 -->
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('usage.compactionFilter') }}
              </label>
              <Select v-model="localFilters.native_compaction_v2" :options="compactionOptions" />
            </div>

            <!-- 管理端专属高级筛选 -->
            <template v-if="scope === 'admin'">
              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.usage.entitlementId') }}
                </label>
                <input
                  :value="entitlementIDInput"
                  data-testid="export-entitlement-id"
                  type="text"
                  inputmode="numeric"
                  class="input w-full"
                  :class="{ 'border-rose-500 focus:border-rose-500 focus:ring-rose-500': entitlementIDInvalid }"
                  :placeholder="t('admin.usage.entitlementIdPlaceholder')"
                  @input="onEntitlementIDInput"
                />
                <p v-if="entitlementIDInvalid" class="mt-1 text-[11px] text-rose-500">
                  {{ t('usage.exportCenter.invalidEntitlementId') }}
                </p>
              </div>

              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.usage.upstreamModelAudit') }}
                </label>
                <Select
                  v-model="localFilters.upstream_model_mismatch"
                  :options="upstreamModelMismatchOptions"
                />
              </div>

              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.usage.requestId') }}
                </label>
                <input
                  v-model="localFilters.request_id"
                  data-testid="export-request-id"
                  type="text"
                  class="input w-full"
                  :placeholder="t('usage.exportCenter.requestIdPlaceholder')"
                />
              </div>
            </template>
          </div>

          <!-- 当前生效筛选条件摘要标签（可单独点 × 移除） -->
          <div class="mt-3 flex flex-wrap items-center gap-1.5">
            <template v-if="activeFilterChips.length > 0">
              <span
                v-for="chip in activeFilterChips"
                :key="chip.key"
                class="inline-flex items-center gap-1.5 rounded-md bg-white px-2.5 py-1 text-xs text-gray-700 shadow-sm ring-1 ring-gray-200 dark:bg-dark-700 dark:text-gray-200 dark:ring-dark-600"
              >
                <span>{{ chip.label }}</span>
                <button
                  type="button"
                  class="text-gray-400 hover:text-rose-500 dark:hover:text-rose-300"
                  :aria-label="`Remove ${chip.label}`"
                  @click="chip.onRemove()"
                >
                  ✕
                </button>
              </span>
            </template>
            <span v-else class="text-xs text-gray-500 dark:text-gray-400">
              {{ scope === 'admin' ? t('usage.exportCenter.allUsersScope') : t('usage.exportCenter.allDataScope') }}
            </span>
          </div>
        </div>
      </div>

      <!-- 2. 导出模式选择：默认推荐汇总报表 + 异步原始明细 -->
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <button
          type="button"
          class="flex flex-col rounded-xl border p-4 text-left transition-all"
          :class="
            exportType === 'summary'
              ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-primary-900/20'
              : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
          "
          @click="exportType = 'summary'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('usage.exportCenter.summaryTitle') }}
            </span>
            <span class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300">
              {{ t('usage.exportCenter.recommended') }}
            </span>
          </div>
          <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-gray-300">
            {{ summaryDesc }}
          </p>
        </button>

        <button
          type="button"
          class="flex flex-col rounded-xl border p-4 text-left transition-all"
          :class="
            exportType === 'detail'
              ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-primary-900/20'
              : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
          "
          @click="exportType = 'detail'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('usage.exportCenter.detailTitle') }}
            </span>
            <span class="rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-semibold text-blue-700 dark:bg-blue-500/20 dark:text-blue-300">
              {{ t('usage.exportCenter.asyncTag') }}
            </span>
          </div>
          <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-gray-300">
            {{ t('usage.exportCenter.detailDesc') }}
          </p>
        </button>
      </div>

      <!-- 3. 汇总维度勾选（仅汇总模式展示） -->
      <div
        v-if="exportType === 'summary'"
        class="rounded-xl border border-gray-200 p-4 dark:border-dark-700"
      >
        <div class="text-xs font-semibold text-gray-700 dark:text-gray-200">
          {{ t('usage.exportCenter.summaryDimensions') }}
        </div>
        <div class="mt-2.5 flex flex-wrap gap-2">
          <button
            v-for="dim in availableDimensions"
            :key="dim.value"
            type="button"
            class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors"
            :class="
              selectedDimensions.includes(dim.value)
                ? 'border-primary-500 bg-primary-600 text-white dark:border-primary-400 dark:bg-primary-500'
                : 'border-gray-200 bg-white text-gray-700 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:bg-dark-700'
            "
            @click="toggleDimension(dim.value)"
          >
            {{ dim.label }}
          </button>
        </div>
      </div>

      <!-- 4. 创建按钮行 -->
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200 bg-white px-4 py-3 dark:border-dark-700 dark:bg-dark-800/80">
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{
            exportType === 'summary'
              ? t('usage.exportCenter.summaryFooterHint')
              : t('usage.exportCenter.detailFooterHint')
          }}
        </p>
        <button
          type="button"
          class="btn btn-primary shrink-0"
          :disabled="submitting || !canSubmit"
          @click="submitExport"
        >
          {{
            submitting
              ? t('usage.exportCenter.submitting')
              : exportType === 'summary'
                ? t('usage.exportCenter.submitSummary')
                : t('usage.exportCenter.submitDetail')
          }}
        </button>
      </div>

      <!-- 5. 异步导出任务中心列表 -->
      <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <h4 class="text-sm font-semibold text-gray-800 dark:text-gray-100">
              {{ t('usage.exportCenter.taskListTitle') }}
            </h4>
            <span
              v-if="hasActiveTasks"
              class="inline-flex items-center gap-1 rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-medium text-blue-700 dark:bg-blue-500/20 dark:text-blue-300"
            >
              <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-blue-500"></span>
              {{ t('usage.exportCenter.autoRefreshing') }}
            </span>
          </div>
          <button type="button" class="btn btn-ghost btn-sm" :disabled="tasksLoading" @click="loadTasks()">
            {{ t('common.refresh') }}
          </button>
        </div>

        <div class="mt-3 space-y-2.5">
          <div v-if="tasksLoading && tasks.length === 0" class="py-4 text-center text-sm text-gray-500 dark:text-gray-400">
            {{ t('usage.exportCenter.loadingTasks') }}
          </div>
          <div v-else-if="loadError && tasks.length === 0" class="py-4 text-center text-sm text-rose-600 dark:text-rose-400">
            {{ loadError }}
          </div>
          <div v-else-if="tasks.length === 0" class="py-6 text-center text-sm text-gray-500 dark:text-gray-400">
            {{ t('usage.exportCenter.noTasks') }}
          </div>
          <div
            v-else
            v-for="task in tasks"
            :key="task.id"
            class="rounded-lg border border-gray-100 bg-gray-50/50 p-3 dark:border-dark-700 dark:bg-dark-800/40"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span :class="statusClass(task.status)" class="rounded-full px-2 py-0.5 text-xs font-semibold">
                  {{ statusLabel(task.status) }}
                </span>
                <span class="rounded bg-gray-200/80 px-1.5 py-0.5 text-[11px] font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-200">
                  {{ task.export_type === 'summary' ? t('usage.exportCenter.typeSummary') : t('usage.exportCenter.typeDetail') }}
                </span>
                <span
                  v-if="task.lane === 'slow'"
                  class="rounded bg-amber-100 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-500/20 dark:text-amber-300"
                >
                  {{ t('usage.exportCenter.slowLane') }}
                </span>
                <span class="text-xs text-gray-400">#{{ task.id }}</span>
              </div>

              <div class="flex items-center gap-2">
                <span class="text-xs text-gray-400">{{ formatDateTime(task.created_at) }}</span>
                <button
                  v-if="task.status === 'succeeded'"
                  type="button"
                  class="btn btn-primary btn-xs"
                  :disabled="downloadingTaskId === task.id"
                  @click="downloadTask(task)"
                >
                  {{
                    downloadingTaskId === task.id
                      ? t('usage.exportCenter.downloading')
                      : t('usage.exportCenter.download')
                  }}
                </button>
                <button
                  v-if="task.status === 'pending' || task.status === 'running'"
                  type="button"
                  class="btn btn-ghost btn-xs text-rose-600 hover:text-rose-700 dark:text-rose-300"
                  :disabled="cancelingTaskId === task.id"
                  @click="cancelTask(task)"
                >
                  {{ t('usage.exportCenter.cancel') }}
                </button>
              </div>
            </div>

            <!-- 进度条（运行中 / 排队中展示） -->
            <div v-if="task.status === 'running' || task.status === 'pending'" class="mt-2.5">
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-700">
                <div
                  class="h-full rounded-full bg-primary-500 transition-all duration-300"
                  :style="{ width: `${task.status === 'pending' ? 5 : Math.max(task.progress_pct, 5)}%` }"
                ></div>
              </div>
            </div>

            <!-- 任务指标信息 -->
            <div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <span>{{ t('usage.exportCenter.range') }}: {{ formatTaskRange(task) }}</span>
              <span v-if="formatTaskScopeSummary(task)" class="text-gray-600 dark:text-gray-300">
                {{ formatTaskScopeSummary(task) }}
              </span>
              <span>{{ t('usage.exportCenter.rows') }}: {{ task.exported_rows.toLocaleString() }}</span>
              <span v-if="task.status === 'running'">{{ task.progress_pct }}%</span>
              <span v-if="task.status === 'succeeded'">
                {{ task.format.toUpperCase() }}
                <template v-if="task.format === 'zip' && task.part_count > 1">
                  · {{ t('usage.exportCenter.partsCount', { count: task.part_count }) }}
                </template>
                · {{ formatBytes(task.file_size_bytes) }}
              </span>
              <span v-if="task.status === 'succeeded' && task.expires_at">
                {{ t('usage.exportCenter.expiresAt') }}: {{ formatDateTime(task.expires_at) }}
              </span>
            </div>

            <div v-if="task.error_message" class="mt-1.5 text-xs text-rose-600 dark:text-rose-400">
              {{ task.error_message }}
            </div>
          </div>
        </div>

        <Pagination
          v-if="tasksTotal > tasksPageSize"
          class="mt-4"
          :total="tasksTotal"
          :page="tasksPage"
          :page-size="tasksPageSize"
          :page-size-options="[6]"
          :show-page-size-selector="false"
          @update:page="handlePageChange"
        />
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end">
        <button type="button" class="btn btn-secondary" @click="handleClose">
          {{ t('common.close') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import { adminAPI } from '@/api/admin'
import type { SimpleApiKey, SimpleUser } from '@/api/admin/usage'
import {
  usageExportAPI,
  type CreateAdminUsageExportRequest,
  type CreateUserUsageExportRequest,
  type UsageExportScope,
  type UsageExportSummaryDimension,
  type UsageExportTask,
  type UsageExportType
} from '@/api/usageExport'

interface LocalExportFilters {
  user_id: number | null
  api_key_id: number | null
  account_id: number | null
  group_id: number | null
  entitlement_id: number | null
  model: string | null
  model_source: 'requested' | 'upstream' | null
  request_type: 'ws_v2' | 'live' | 'stream' | 'sync' | 'cyber' | null
  native_compaction_v2: boolean | null
  billing_type: number | null
  billing_mode: string | null
  upstream_model_mismatch: boolean | null
  request_id: string
}

interface SimpleAccount {
  id: number
  name: string
}

interface DatePresetItem {
  key: string
  label: string
  start: string
  end: string
}

interface Props {
  show: boolean
  scope: UsageExportScope
  startDate: string
  endDate: string
  timezone?: string
  /** 当前页面筛选条件（每次打开弹窗时作为默认初始值带入，弹窗内修改不影响主页面） */
  filters: Record<string, unknown>
  /** 兼容保留字段 */
  filterLabels?: string[]
  /** 候选模型列表（字符串或 SelectOption） */
  modelOptions?: Array<string | SelectOption>
  /** 用户端：当前用户的 API 密钥下拉选项 */
  apiKeyOptions?: SelectOption[]
  /** 用户端：可用分组下拉选项 */
  groupOptions?: SelectOption[]
  /** 用户端：是否展示余额/订阅计费类型筛选 */
  subscriptionEnabled?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  subscriptionEnabled: true
})
const emit = defineEmits<{
  close: []
  activeCountChange: [count: number]
}>()

const { t } = useI18n()
const appStore = useAppStore()

// 本地可编辑的时间与筛选范围
const localStartDate = ref(props.startDate)
const localEndDate = ref(props.endDate)
const showAdvancedFilters = ref(false)
const entitlementIDInput = ref('')

const createEmptyFilters = (): LocalExportFilters => ({
  user_id: null,
  api_key_id: null,
  account_id: null,
  group_id: null,
  entitlement_id: null,
  model: null,
  model_source: null,
  request_type: null,
  native_compaction_v2: null,
  billing_type: null,
  billing_mode: null,
  upstream_model_mismatch: null,
  request_id: ''
})

const localFilters = reactive<LocalExportFilters>(createEmptyFilters())

// 管理端动态检索状态
const userSearchRef = ref<HTMLElement | null>(null)
const apiKeySearchRef = ref<HTMLElement | null>(null)
const accountSearchRef = ref<HTMLElement | null>(null)

const userKeyword = ref('')
const userResults = ref<SimpleUser[]>([])
const showUserDropdown = ref(false)
const selectedUserLabel = ref('')

const apiKeyKeyword = ref('')
const apiKeyResults = ref<SimpleApiKey[]>([])
const showApiKeyDropdown = ref(false)
const selectedApiKeyLabel = ref('')

const accountKeyword = ref('')
const accountResults = ref<SimpleAccount[]>([])
const showAccountDropdown = ref(false)
const selectedAccountLabel = ref('')

const adminGroupOptions = ref<SelectOption[]>([])
let adminGroupsLoaded = false

let userSearchTimer: ReturnType<typeof setTimeout> | null = null
let apiKeySearchTimer: ReturnType<typeof setTimeout> | null = null
let accountSearchTimer: ReturnType<typeof setTimeout> | null = null
let userSearchSeq = 0
let apiKeySearchSeq = 0
let accountSearchSeq = 0
let initLabelSeq = 0

const exportType = ref<UsageExportType>('summary')
const selectedDimensions = ref<UsageExportSummaryDimension[]>(
  props.scope === 'admin' ? ['day', 'user', 'model'] : ['day', 'api_key', 'model']
)

const tasks = ref<UsageExportTask[]>([])
const tasksLoading = ref(false)
const loadError = ref('')
const tasksPage = ref(1)
const tasksPageSize = ref(6)
const tasksTotal = ref(0)
const submitting = ref(false)
const downloadingTaskId = ref<number | null>(null)
const cancelingTaskId = ref<number | null>(null)
const pendingAutoDownloadTaskId = ref<number | null>(null)

let pollTimer: ReturnType<typeof setInterval> | null = null
let requestSeq = 0

// 日期工具（本地时区 YYYY-MM-DD）
const formatLocalDate = (d: Date): string => {
  const year = d.getFullYear()
  const month = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

const parseDateUTC = (ymd: string): number | null => {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(ymd)) return null
  const [y, m, d] = ymd.split('-').map(Number)
  const utc = Date.UTC(y, m - 1, d)
  const check = new Date(utc)
  if (check.getUTCFullYear() !== y || check.getUTCMonth() !== m - 1 || check.getUTCDate() !== d) {
    return null
  }
  return utc
}

const tomorrowStr = computed(() => {
  const d = new Date()
  d.setDate(d.getDate() + 1)
  return formatLocalDate(d)
})

const summaryMaxRangeDays = computed(() => (props.scope === 'admin' ? 180 : 90))

const maxRangeDays = computed(() => {
  if (exportType.value === 'detail') return 31
  return summaryMaxRangeDays.value
})

const clampQuickDays = computed(() => (exportType.value === 'detail' ? 30 : summaryMaxRangeDays.value))

const selectedDays = computed(() => {
  const s = parseDateUTC(localStartDate.value)
  const e = parseDateUTC(localEndDate.value)
  if (s === null || e === null) return 0
  if (e < s) return -1
  return Math.round((e - s) / 86400000) + 1
})

const dateValidationError = computed(() => {
  if (selectedDays.value <= 0) return t('usage.exportCenter.invalidDateRange')
  if (selectedDays.value > maxRangeDays.value) {
    return t('usage.exportCenter.rangeTooLarge', {
      days: selectedDays.value,
      max: maxRangeDays.value
    })
  }
  return ''
})

const makeLastNDaysRange = (n: number): { start: string; end: string } => {
  const end = new Date()
  const start = new Date(end.getFullYear(), end.getMonth(), end.getDate() - (n - 1))
  return { start: formatLocalDate(start), end: formatLocalDate(end) }
}

const datePresets = computed<DatePresetItem[]>(() => {
  const now = new Date()
  const today = formatLocalDate(now)
  const yesterdayDate = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1)
  const yesterday = formatLocalDate(yesterdayDate)
  const thisMonthStart = formatLocalDate(new Date(now.getFullYear(), now.getMonth(), 1))
  const lastMonthStart = formatLocalDate(new Date(now.getFullYear(), now.getMonth() - 1, 1))
  const lastMonthEnd = formatLocalDate(new Date(now.getFullYear(), now.getMonth(), 0))
  const last7 = makeLastNDaysRange(7)
  const last30 = makeLastNDaysRange(30)

  const items: DatePresetItem[] = [
    { key: 'today', label: t('usage.exportCenter.presetToday'), start: today, end: today },
    { key: 'yesterday', label: t('usage.exportCenter.presetYesterday'), start: yesterday, end: yesterday },
    { key: '7d', label: t('usage.exportCenter.presetLast7Days'), start: last7.start, end: last7.end },
    { key: '30d', label: t('usage.exportCenter.presetLast30Days'), start: last30.start, end: last30.end },
    { key: 'thisMonth', label: t('usage.exportCenter.presetThisMonth'), start: thisMonthStart, end: today },
    { key: 'lastMonth', label: t('usage.exportCenter.presetLastMonth'), start: lastMonthStart, end: lastMonthEnd }
  ]
  if (exportType.value === 'summary') {
    const last90 = makeLastNDaysRange(90)
    items.push({ key: '90d', label: t('usage.exportCenter.presetLast90Days'), start: last90.start, end: last90.end })
    if (props.scope === 'admin') {
      const last180 = makeLastNDaysRange(180)
      items.push({
        key: '180d',
        label: t('usage.exportCenter.presetLast180Days'),
        start: last180.start,
        end: last180.end
      })
    }
  }
  return items
})

const isPresetActive = (preset: DatePresetItem): boolean =>
  localStartDate.value === preset.start && localEndDate.value === preset.end

const applyDatePreset = (preset: DatePresetItem) => {
  localStartDate.value = preset.start
  localEndDate.value = preset.end
}

const applyLastNDays = (days: number) => {
  const range = makeLastNDaysRange(days)
  localStartDate.value = range.start
  localEndDate.value = range.end
}

// 下拉选项
const resolvedModelOptions = computed<SelectOption[]>(() => {
  const raw = props.modelOptions ?? []
  const seen = new Set<string>()
  const list: SelectOption[] = [{ value: null, label: t('admin.usage.allModels') }]
  for (const item of raw) {
    if (typeof item === 'string') {
      const m = item.trim()
      if (m && !seen.has(m)) {
        seen.add(m)
        list.push({ value: m, label: m })
      }
    } else if (item && item.value !== null && item.value !== undefined && item.value !== '') {
      const v = String(item.value)
      if (!seen.has(v)) {
        seen.add(v)
        list.push({ value: v, label: item.label })
      }
    }
  }
  if (localFilters.model && !seen.has(localFilters.model)) {
    list.push({ value: localFilters.model, label: localFilters.model })
  }
  return list
})

const resolvedGroupOptions = computed<SelectOption[]>(() => {
  if (props.scope === 'admin') {
    return [{ value: null, label: t('admin.usage.allGroups') }, ...adminGroupOptions.value]
  }
  const incoming = props.groupOptions ?? []
  if (incoming.some((opt) => opt.value === null)) return incoming
  return [{ value: null, label: t('admin.usage.allGroups') }, ...incoming]
})

const resolvedUserApiKeyOptions = computed<SelectOption[]>(() => {
  const incoming = props.apiKeyOptions ?? []
  if (incoming.some((opt) => opt.value === null)) return incoming
  return [{ value: null, label: t('usage.allApiKeys') }, ...incoming]
})

const requestTypeOptions = computed<SelectOption[]>(() => {
  const opts: SelectOption[] = [
    { value: null, label: t('admin.usage.allTypes') },
    { value: 'ws_v2', label: t('usage.ws') },
    { value: 'live', label: t('usage.live') },
    { value: 'stream', label: t('usage.stream') },
    { value: 'sync', label: t('usage.sync') }
  ]
  if (props.scope === 'admin') {
    opts.push({ value: 'cyber', label: t('usage.cyber') })
  }
  return opts
})

const billingTypeOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allBillingTypes') },
  { value: 0, label: t('admin.usage.billingTypeBalance') },
  { value: 1, label: t('admin.usage.billingTypeSubscription') }
])

const billingModeOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allBillingModes') },
  { value: 'token', label: t('admin.usage.billingModeToken') },
  { value: 'per_request', label: t('admin.usage.billingModePerRequest') },
  { value: 'image', label: t('admin.usage.billingModeImage') },
  { value: 'video', label: t('admin.usage.billingModeVideo') }
])

const compactionOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('usage.allCompactionTypes') },
  { value: true, label: t('usage.compactionOnly') }
])

const upstreamModelMismatchOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allUpstreamModelAudit') },
  { value: true, label: t('admin.usage.upstreamModelMismatchOnly') },
  { value: false, label: t('admin.usage.upstreamModelMatchedOnly') }
])

const entitlementIDInvalid = computed(() => {
  const value = entitlementIDInput.value.trim()
  if (!value) return false
  if (!/^[1-9]\d*$/.test(value)) return true
  return !Number.isSafeInteger(Number(value))
})

const onEntitlementIDInput = (event: Event) => {
  const value = (event.target as HTMLInputElement).value
  entitlementIDInput.value = value
  const trimmed = value.trim()
  if (!trimmed) {
    localFilters.entitlement_id = null
    return
  }
  if (!/^[1-9]\d*$/.test(trimmed)) return
  const parsed = Number(trimmed)
  if (!Number.isSafeInteger(parsed)) return
  localFilters.entitlement_id = parsed
}

const availableDimensions = computed<Array<{ value: UsageExportSummaryDimension; label: string }>>(() => {
  const base: Array<{ value: UsageExportSummaryDimension; label: string }> = [
    { value: 'day', label: t('usage.exportCenter.dimDay') },
    { value: 'api_key', label: t('usage.exportCenter.dimApiKey') },
    { value: 'model', label: t('usage.exportCenter.dimModel') },
    { value: 'group', label: t('usage.exportCenter.dimGroup') },
    { value: 'billing_mode', label: t('usage.exportCenter.dimBillingMode') }
  ]
  if (props.scope === 'admin') {
    return [
      base[0],
      { value: 'user', label: t('usage.exportCenter.dimUser') },
      base[1],
      { value: 'account', label: t('usage.exportCenter.dimAccount') },
      base[2],
      base[3],
      { value: 'entitlement', label: t('usage.exportCenter.dimEntitlement') },
      base[4]
    ]
  }
  return base
})

const summaryDesc = computed(() =>
  props.scope === 'admin' ? t('usage.exportCenter.summaryDescAdmin') : t('usage.exportCenter.summaryDescUser')
)

// 高级筛选项计数
const advancedFilterCount = computed(() => {
  let n = 0
  if (localFilters.request_type) n++
  if (localFilters.billing_type !== null) n++
  if (localFilters.billing_mode) n++
  if (localFilters.native_compaction_v2 === true) n++
  if (props.scope === 'admin') {
    if (localFilters.entitlement_id) n++
    if (localFilters.upstream_model_mismatch !== null) n++
    if (localFilters.request_id.trim()) n++
  }
  return n
})

const findOptionLabel = (options: SelectOption[], value: unknown): string | null => {
  const found = options.find((opt) => opt.value === value)
  return found ? String(found.label) : null
}

// 活跃筛选条件芯片（支持点击 × 单个清除）
const activeFilterChips = computed<Array<{ key: string; label: string; onRemove: () => void }>>(() => {
  const chips: Array<{ key: string; label: string; onRemove: () => void }> = []
  if (props.scope === 'admin' && localFilters.user_id) {
    const display = selectedUserLabel.value
      ? `${selectedUserLabel.value} (#${localFilters.user_id})`
      : `#${localFilters.user_id}`
    chips.push({
      key: 'user_id',
      label: `${t('admin.usage.user')}: ${display}`,
      onRemove: clearUser
    })
  }
  if (localFilters.api_key_id) {
    const display =
      props.scope === 'admin'
        ? selectedApiKeyLabel.value || `#${localFilters.api_key_id}`
        : findOptionLabel(resolvedUserApiKeyOptions.value, localFilters.api_key_id) || `#${localFilters.api_key_id}`
    chips.push({
      key: 'api_key_id',
      label: `${t('usage.apiKeyFilter')}: ${display}`,
      onRemove: clearApiKey
    })
  }
  if (localFilters.group_id) {
    const display = findOptionLabel(resolvedGroupOptions.value, localFilters.group_id) || `#${localFilters.group_id}`
    chips.push({
      key: 'group_id',
      label: `${t('admin.usage.group')}: ${display}`,
      onRemove: () => {
        localFilters.group_id = null
      }
    })
  }
  if (localFilters.model) {
    chips.push({
      key: 'model',
      label: `${t('usage.model')}: ${localFilters.model}`,
      onRemove: () => {
        localFilters.model = null
      }
    })
  }
  if (props.scope === 'admin' && localFilters.account_id) {
    const display = selectedAccountLabel.value
      ? `${selectedAccountLabel.value} (#${localFilters.account_id})`
      : `#${localFilters.account_id}`
    chips.push({
      key: 'account_id',
      label: `${t('admin.usage.account')}: ${display}`,
      onRemove: clearAccount
    })
  }
  if (localFilters.request_type) {
    const display = findOptionLabel(requestTypeOptions.value, localFilters.request_type) || localFilters.request_type
    chips.push({
      key: 'request_type',
      label: `${t('usage.type')}: ${display}`,
      onRemove: () => {
        localFilters.request_type = null
      }
    })
  }
  if (localFilters.billing_type !== null) {
    const display = findOptionLabel(billingTypeOptions.value, localFilters.billing_type) || String(localFilters.billing_type)
    chips.push({
      key: 'billing_type',
      label: `${t('admin.usage.billingType')}: ${display}`,
      onRemove: () => {
        localFilters.billing_type = null
      }
    })
  }
  if (localFilters.billing_mode) {
    const display = findOptionLabel(billingModeOptions.value, localFilters.billing_mode) || localFilters.billing_mode
    chips.push({
      key: 'billing_mode',
      label: `${t('admin.usage.billingMode')}: ${display}`,
      onRemove: () => {
        localFilters.billing_mode = null
      }
    })
  }
  if (localFilters.native_compaction_v2 === true) {
    chips.push({
      key: 'native_compaction_v2',
      label: t('usage.compactionOnly'),
      onRemove: () => {
        localFilters.native_compaction_v2 = null
      }
    })
  }
  if (props.scope === 'admin' && localFilters.entitlement_id) {
    chips.push({
      key: 'entitlement_id',
      label: `${t('admin.usage.entitlementId')}: #${localFilters.entitlement_id}`,
      onRemove: () => {
        localFilters.entitlement_id = null
        entitlementIDInput.value = ''
      }
    })
  }
  if (props.scope === 'admin' && localFilters.upstream_model_mismatch !== null) {
    const display =
      findOptionLabel(upstreamModelMismatchOptions.value, localFilters.upstream_model_mismatch) ||
      String(localFilters.upstream_model_mismatch)
    chips.push({
      key: 'upstream_model_mismatch',
      label: `${t('admin.usage.upstreamModelAudit')}: ${display}`,
      onRemove: () => {
        localFilters.upstream_model_mismatch = null
      }
    })
  }
  if (props.scope === 'admin' && localFilters.request_id.trim()) {
    chips.push({
      key: 'request_id',
      label: `${t('admin.usage.requestId')}: ${localFilters.request_id.trim()}`,
      onRemove: () => {
        localFilters.request_id = ''
      }
    })
  }
  return chips
})

const hasAnyFilter = computed(() => activeFilterChips.value.length > 0 || entitlementIDInput.value.trim() !== '')

const toPositiveInt = (val: unknown): number | null => {
  if (typeof val === 'number' && Number.isFinite(val) && val > 0) return Math.trunc(val)
  if (typeof val === 'string' && val.trim() !== '') {
    const n = Number(val.trim())
    if (Number.isFinite(n) && n > 0) return Math.trunc(n)
  }
  return null
}

const toFiniteInt = (val: unknown): number | null => {
  if (typeof val === 'number' && Number.isFinite(val)) return Math.trunc(val)
  if (typeof val === 'string' && val.trim() !== '') {
    const n = Number(val.trim())
    if (Number.isFinite(n)) return Math.trunc(n)
  }
  return null
}

const normalizePropFilters = (): LocalExportFilters => {
  const f = props.filters || {}
  const next = createEmptyFilters()
  if (props.scope === 'admin') {
    next.user_id = toPositiveInt(f.user_id)
    next.account_id = toPositiveInt(f.account_id)
    next.entitlement_id = toPositiveInt(f.entitlement_id)
    if (f.model_source === 'requested' || f.model_source === 'upstream') next.model_source = f.model_source
    if (typeof f.request_id === 'string') next.request_id = f.request_id.trim()
    if (typeof f.upstream_model_mismatch === 'boolean') next.upstream_model_mismatch = f.upstream_model_mismatch
  }
  next.api_key_id = toPositiveInt(f.api_key_id)
  next.group_id = toPositiveInt(f.group_id)
  if (typeof f.model === 'string' && f.model.trim()) next.model = f.model.trim()
  if (
    f.request_type === 'ws_v2' ||
    f.request_type === 'live' ||
    f.request_type === 'stream' ||
    f.request_type === 'sync' ||
    f.request_type === 'cyber'
  ) {
    next.request_type = f.request_type
  } else if (typeof f.stream === 'boolean') {
    next.request_type = f.stream ? 'stream' : 'sync'
  }
  if (typeof f.native_compaction_v2 === 'boolean') next.native_compaction_v2 = f.native_compaction_v2
  next.billing_type = toFiniteInt(f.billing_type)
  if (typeof f.billing_mode === 'string' && f.billing_mode.trim()) next.billing_mode = f.billing_mode.trim()
  return next
}

const isModifiedFromPage = computed(() => {
  if (localStartDate.value !== props.startDate || localEndDate.value !== props.endDate) return true
  const base = normalizePropFilters()
  return (
    localFilters.user_id !== base.user_id ||
    localFilters.api_key_id !== base.api_key_id ||
    localFilters.account_id !== base.account_id ||
    localFilters.group_id !== base.group_id ||
    localFilters.entitlement_id !== base.entitlement_id ||
    (localFilters.model || null) !== (base.model || null) ||
    localFilters.request_type !== base.request_type ||
    localFilters.native_compaction_v2 !== base.native_compaction_v2 ||
    localFilters.billing_type !== base.billing_type ||
    (localFilters.billing_mode || null) !== (base.billing_mode || null) ||
    localFilters.upstream_model_mismatch !== base.upstream_model_mismatch ||
    localFilters.request_id.trim() !== base.request_id.trim()
  )
})

const canSubmit = computed(() => {
  if (dateValidationError.value) return false
  if (props.scope === 'admin' && entitlementIDInvalid.value) return false
  if (exportType.value === 'summary' && selectedDimensions.value.length === 0) return false
  return true
})

const hasActiveTasks = computed(() =>
  tasks.value.some((task) => task.status === 'pending' || task.status === 'running')
)

// 管理端异步搜索 & 回显
const loadAdminGroupsIfNeeded = async () => {
  if (props.scope !== 'admin' || adminGroupsLoaded) return
  adminGroupsLoaded = true
  try {
    const res = await adminAPI.groups.list(1, 1000)
    adminGroupOptions.value = (res.items || []).map((g: any) => ({ value: g.id, label: g.name }))
  } catch {
    adminGroupsLoaded = false
  }
}

const resolveInitialAdminLabels = async () => {
  if (props.scope !== 'admin') return
  const seq = ++initLabelSeq
  const userId = localFilters.user_id
  const apiKeyId = localFilters.api_key_id
  const accountId = localFilters.account_id

  if (userId) {
    userKeyword.value = `#${userId}`
    try {
      const u = await adminAPI.users.getById(userId, true)
      if (seq === initLabelSeq && localFilters.user_id === userId) {
        selectedUserLabel.value = u.email || `#${userId}`
        userKeyword.value = u.email || `#${userId}`
      }
    } catch {
      // 保留 #ID 回退显示
    }
  }
  if (apiKeyId) {
    apiKeyKeyword.value = `#${apiKeyId}`
    try {
      const keys = await adminAPI.usage.searchApiKeys(userId ?? undefined, '')
      if (seq === initLabelSeq && localFilters.api_key_id === apiKeyId) {
        apiKeyResults.value = keys
        const hit = keys.find((k) => k.id === apiKeyId)
        if (hit) {
          selectedApiKeyLabel.value = hit.name || `#${hit.id}`
          apiKeyKeyword.value = hit.name || `#${hit.id}`
        }
      }
    } catch {
      // 保留 #ID 回退显示
    }
  }
  if (accountId) {
    accountKeyword.value = `#${accountId}`
    try {
      const acc = await adminAPI.accounts.getById(accountId)
      if (seq === initLabelSeq && localFilters.account_id === accountId) {
        selectedAccountLabel.value = acc.name || `#${accountId}`
        accountKeyword.value = acc.name || `#${accountId}`
      }
    } catch {
      // 保留 #ID 回退显示
    }
  }
}

const syncFromProps = () => {
  localStartDate.value = props.startDate
  localEndDate.value = props.endDate
  const next = normalizePropFilters()
  Object.assign(localFilters, next)
  entitlementIDInput.value = next.entitlement_id ? String(next.entitlement_id) : ''

  userKeyword.value = ''
  selectedUserLabel.value = ''
  userResults.value = []
  showUserDropdown.value = false

  apiKeyKeyword.value = ''
  selectedApiKeyLabel.value = ''
  apiKeyResults.value = []
  showApiKeyDropdown.value = false

  accountKeyword.value = ''
  selectedAccountLabel.value = ''
  accountResults.value = []
  showAccountDropdown.value = false

  showAdvancedFilters.value = advancedFilterCount.value > 0

  if (props.scope === 'admin') {
    void loadAdminGroupsIfNeeded()
    void resolveInitialAdminLabels()
  }
}

const clearAllFilters = () => {
  ++initLabelSeq
  Object.assign(localFilters, createEmptyFilters())
  entitlementIDInput.value = ''
  userKeyword.value = ''
  selectedUserLabel.value = ''
  userResults.value = []
  showUserDropdown.value = false
  apiKeyKeyword.value = ''
  selectedApiKeyLabel.value = ''
  apiKeyResults.value = []
  showApiKeyDropdown.value = false
  accountKeyword.value = ''
  selectedAccountLabel.value = ''
  accountResults.value = []
  showAccountDropdown.value = false
}

const debounceUserSearch = () => {
  if (userSearchTimer) clearTimeout(userSearchTimer)
  const q = userKeyword.value.trim()
  if (!q) {
    userResults.value = []
    if (localFilters.user_id !== null) {
      localFilters.user_id = null
      selectedUserLabel.value = ''
      clearApiKey()
    }
    return
  }
  const seq = ++userSearchSeq
  userSearchTimer = setTimeout(async () => {
    try {
      const results = await adminAPI.usage.searchUsers(q)
      if (seq === userSearchSeq) {
        userResults.value = results.sort((a, b) => Number(a.deleted) - Number(b.deleted))
      }
    } catch {
      if (seq === userSearchSeq) userResults.value = []
    }
  }, 250)
}

const selectUser = async (u: SimpleUser) => {
  if (userSearchTimer) clearTimeout(userSearchTimer)
  ++userSearchSeq
  localFilters.user_id = u.id
  selectedUserLabel.value = u.email
  userKeyword.value = u.email
  showUserDropdown.value = false
  clearApiKey()
  const keySeq = ++apiKeySearchSeq
  try {
    const keys = await adminAPI.usage.searchApiKeys(u.id, '')
    if (keySeq === apiKeySearchSeq && localFilters.user_id === u.id) {
      apiKeyResults.value = keys
    }
  } catch {
    if (keySeq === apiKeySearchSeq) {
      apiKeyResults.value = []
    }
  }
}

const clearUser = () => {
  if (userSearchTimer) clearTimeout(userSearchTimer)
  ++userSearchSeq
  localFilters.user_id = null
  selectedUserLabel.value = ''
  userKeyword.value = ''
  userResults.value = []
  showUserDropdown.value = false
  clearApiKey()
}

const debounceApiKeySearch = () => {
  if (apiKeySearchTimer) clearTimeout(apiKeySearchTimer)
  const q = apiKeyKeyword.value.trim()
  if (!q && localFilters.api_key_id !== null) {
    localFilters.api_key_id = null
    selectedApiKeyLabel.value = ''
  }
  const seq = ++apiKeySearchSeq
  apiKeySearchTimer = setTimeout(async () => {
    try {
      const results = await adminAPI.usage.searchApiKeys(localFilters.user_id ?? undefined, q)
      if (seq === apiKeySearchSeq) {
        apiKeyResults.value = results
      }
    } catch {
      if (seq === apiKeySearchSeq) apiKeyResults.value = []
    }
  }, 250)
}

const onApiKeyFocus = () => {
  showApiKeyDropdown.value = true
  if (apiKeyResults.value.length === 0) {
    debounceApiKeySearch()
  }
}

const selectApiKey = (k: SimpleApiKey) => {
  if (apiKeySearchTimer) clearTimeout(apiKeySearchTimer)
  ++apiKeySearchSeq
  localFilters.api_key_id = k.id
  selectedApiKeyLabel.value = k.name || `#${k.id}`
  apiKeyKeyword.value = k.name || `#${k.id}`
  showApiKeyDropdown.value = false
}

const clearApiKey = () => {
  if (apiKeySearchTimer) clearTimeout(apiKeySearchTimer)
  ++apiKeySearchSeq
  localFilters.api_key_id = null
  selectedApiKeyLabel.value = ''
  apiKeyKeyword.value = ''
  apiKeyResults.value = []
  showApiKeyDropdown.value = false
}

const debounceAccountSearch = () => {
  if (accountSearchTimer) clearTimeout(accountSearchTimer)
  const q = accountKeyword.value.trim()
  if (!q) {
    accountResults.value = []
    localFilters.account_id = null
    selectedAccountLabel.value = ''
    return
  }
  const seq = ++accountSearchSeq
  accountSearchTimer = setTimeout(async () => {
    try {
      const res = await adminAPI.accounts.list(1, 20, { search: q })
      if (seq === accountSearchSeq) {
        accountResults.value = (res.items || []).map((a) => ({ id: a.id, name: a.name }))
      }
    } catch {
      if (seq === accountSearchSeq) accountResults.value = []
    }
  }, 250)
}

const selectAccount = (a: SimpleAccount) => {
  if (accountSearchTimer) clearTimeout(accountSearchTimer)
  ++accountSearchSeq
  localFilters.account_id = a.id
  selectedAccountLabel.value = a.name
  accountKeyword.value = a.name
  showAccountDropdown.value = false
}

const clearAccount = () => {
  if (accountSearchTimer) clearTimeout(accountSearchTimer)
  ++accountSearchSeq
  localFilters.account_id = null
  selectedAccountLabel.value = ''
  accountKeyword.value = ''
  accountResults.value = []
  showAccountDropdown.value = false
}

const onDocumentClick = (e: MouseEvent) => {
  const target = e.target as Node | null
  if (!target) return
  if (!(userSearchRef.value?.contains(target) ?? false)) {
    if (showUserDropdown.value) {
      showUserDropdown.value = false
      userKeyword.value = localFilters.user_id ? selectedUserLabel.value || `#${localFilters.user_id}` : ''
    }
  }
  if (!(apiKeySearchRef.value?.contains(target) ?? false)) {
    if (showApiKeyDropdown.value) {
      showApiKeyDropdown.value = false
      apiKeyKeyword.value = localFilters.api_key_id ? selectedApiKeyLabel.value || `#${localFilters.api_key_id}` : ''
    }
  }
  if (!(accountSearchRef.value?.contains(target) ?? false)) {
    if (showAccountDropdown.value) {
      showAccountDropdown.value = false
      accountKeyword.value = localFilters.account_id ? selectedAccountLabel.value || `#${localFilters.account_id}` : ''
    }
  }
}

const toggleDimension = (dim: UsageExportSummaryDimension) => {
  const idx = selectedDimensions.value.indexOf(dim)
  if (idx >= 0) {
    if (selectedDimensions.value.length <= 1) return
    selectedDimensions.value.splice(idx, 1)
  } else {
    selectedDimensions.value.push(dim)
  }
}

let isUnmounted = false
let dialogSessionSeq = 0

const stopPolling = () => {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

const syncPolling = () => {
  if (!isUnmounted && props.show && hasActiveTasks.value) {
    if (pollTimer === null) {
      pollTimer = setInterval(() => {
        void loadTasks(true)
      }, 2500)
    }
  } else {
    stopPolling()
  }
}

const loadTasks = async (silent = false) => {
  if (isUnmounted) return
  const seq = ++requestSeq
  if (!silent) tasksLoading.value = true
  try {
    const res =
      props.scope === 'admin'
        ? await usageExportAPI.listAdminExportTasks(tasksPage.value, tasksPageSize.value)
        : await usageExportAPI.listUserExportTasks(tasksPage.value, tasksPageSize.value)
    if (isUnmounted || seq !== requestSeq) return
    loadError.value = ''
    tasks.value = res.items || []
    tasksTotal.value = res.total || 0
    const activeCount = tasks.value.filter((item) => item.status === 'pending' || item.status === 'running').length
    emit('activeCountChange', activeCount)

    // 刚提交的快速汇总任务若在打开窗口期间秒级完成，自动拉起浏览器下载
    if (props.show && !isUnmounted && pendingAutoDownloadTaskId.value !== null) {
      const target = tasks.value.find((item) => item.id === pendingAutoDownloadTaskId.value)
      if (target && target.status === 'succeeded') {
        pendingAutoDownloadTaskId.value = null
        void downloadTask(target)
      } else if (target && (target.status === 'failed' || target.status === 'canceled')) {
        pendingAutoDownloadTaskId.value = null
      }
    }
  } catch (error: any) {
    if (!silent && !isUnmounted && props.show && seq === requestSeq) {
      loadError.value = error?.message || t('usage.failedToLoad')
      console.error('Failed to load export tasks:', error)
    }
  } finally {
    if (seq === requestSeq) {
      tasksLoading.value = false
      syncPolling()
    }
  }
}

const buildCreatePayload = (): CreateUserUsageExportRequest | CreateAdminUsageExportRequest => {
  const tz = props.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai'
  const base: CreateUserUsageExportRequest = {
    export_type: exportType.value,
    start_date: localStartDate.value,
    end_date: localEndDate.value,
    timezone: tz
  }
  if (exportType.value === 'summary') {
    base.summary_group_by = [...selectedDimensions.value]
  }
  if (localFilters.api_key_id && localFilters.api_key_id > 0) base.api_key_id = localFilters.api_key_id
  if (localFilters.group_id && localFilters.group_id > 0) base.group_id = localFilters.group_id
  if (localFilters.model && localFilters.model.trim()) base.model = localFilters.model.trim()
  if (localFilters.request_type) {
    base.request_type = localFilters.request_type
  }
  if (localFilters.native_compaction_v2 === true) base.native_compaction_v2 = true
  if (localFilters.billing_type !== null) base.billing_type = localFilters.billing_type
  if (localFilters.billing_mode && localFilters.billing_mode.trim()) base.billing_mode = localFilters.billing_mode.trim()

  if (props.scope !== 'admin') {
    return base
  }
  const adminPayload: CreateAdminUsageExportRequest = { ...base }
  if (localFilters.user_id && localFilters.user_id > 0) adminPayload.user_id = localFilters.user_id
  if (localFilters.account_id && localFilters.account_id > 0) adminPayload.account_id = localFilters.account_id
  if (localFilters.entitlement_id && localFilters.entitlement_id > 0) {
    adminPayload.entitlement_id = localFilters.entitlement_id
  }
  if (localFilters.model_source === 'requested' || localFilters.model_source === 'upstream') {
    adminPayload.model_source = localFilters.model_source
  }
  if (localFilters.request_id.trim()) adminPayload.request_id = localFilters.request_id.trim()
  if (typeof localFilters.upstream_model_mismatch === 'boolean') {
    adminPayload.upstream_model_mismatch = localFilters.upstream_model_mismatch
  }
  return adminPayload
}

const submitExport = async () => {
  if (!canSubmit.value || submitting.value) return
  const session = dialogSessionSeq
  submitting.value = true
  try {
    const payload = buildCreatePayload()
    const created =
      props.scope === 'admin'
        ? await usageExportAPI.createAdminExportTask(payload as CreateAdminUsageExportRequest)
        : await usageExportAPI.createUserExportTask(payload)

    appStore.showSuccess(t('usage.exportCenter.createdSuccess'))
    if (!isUnmounted && props.show && session === dialogSessionSeq) {
      if (created.export_type === 'summary') {
        pendingAutoDownloadTaskId.value = created.id
      }
      tasksPage.value = 1
      await loadTasks()
    }
  } catch (error: any) {
    const msg = error?.message || t('usage.exportFailed')
    appStore.showError(msg)
  } finally {
    submitting.value = false
  }
}

const downloadTask = async (task: UsageExportTask) => {
  if (downloadingTaskId.value !== null) return
  downloadingTaskId.value = task.id
  try {
    const res =
      props.scope === 'admin'
        ? await usageExportAPI.createAdminExportDownloadURL(task.id)
        : await usageExportAPI.createUserExportDownloadURL(task.id)
    usageExportAPI.triggerNativeExportDownload(res.url, res.file_name || task.file_name || undefined)
    appStore.showSuccess(t('usage.exportSuccess'))
  } catch (error: any) {
    appStore.showError(error?.message || t('usage.exportFailed'))
  } finally {
    downloadingTaskId.value = null
  }
}

const cancelTask = async (task: UsageExportTask) => {
  if (cancelingTaskId.value !== null) return
  const session = dialogSessionSeq
  cancelingTaskId.value = task.id
  if (pendingAutoDownloadTaskId.value === task.id) {
    pendingAutoDownloadTaskId.value = null
  }
  try {
    if (props.scope === 'admin') {
      await usageExportAPI.cancelAdminExportTask(task.id)
    } else {
      await usageExportAPI.cancelUserExportTask(task.id)
    }
    appStore.showInfo(t('usage.exportCancelled'))
    if (!isUnmounted && props.show && session === dialogSessionSeq) {
      await loadTasks(true)
    }
  } catch (error: any) {
    appStore.showError(error?.message || t('common.error'))
  } finally {
    cancelingTaskId.value = null
  }
}

const handlePageChange = (page: number) => {
  tasksPage.value = page
  void loadTasks()
}

const handleClose = () => {
  stopPolling()
  pendingAutoDownloadTaskId.value = null
  emit('close')
}

const statusLabel = (status: string): string => {
  const keyMap: Record<string, string> = {
    pending: 'usage.exportCenter.statusPending',
    running: 'usage.exportCenter.statusRunning',
    succeeded: 'usage.exportCenter.statusSucceeded',
    failed: 'usage.exportCenter.statusFailed',
    canceled: 'usage.exportCenter.statusCanceled',
    expired: 'usage.exportCenter.statusExpired'
  }
  return keyMap[status] ? t(keyMap[status]) : status
}

const statusClass = (status: string): string => {
  switch (status) {
    case 'succeeded':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300'
    case 'running':
      return 'bg-blue-100 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300'
    case 'pending':
      return 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300'
    case 'failed':
      return 'bg-rose-100 text-rose-700 dark:bg-rose-500/20 dark:text-rose-300'
    default:
      return 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}

const formatDateTime = (raw: string): string => {
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString()
}

const formatDateInTimezone = (date: Date, tz?: string): string => {
  if (Number.isNaN(date.getTime())) return ''
  try {
    const parts = new Intl.DateTimeFormat('en-CA', {
      timeZone: tz || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
      year: 'numeric',
      month: '2-digit',
      day: '2-digit'
    }).formatToParts(date)
    const y = parts.find((p) => p.type === 'year')?.value
    const m = parts.find((p) => p.type === 'month')?.value
    const d = parts.find((p) => p.type === 'day')?.value
    if (y && m && d) return `${y}-${m}-${d}`
  } catch {
    // 非法时区回退到 UTC 日期
  }
  return date.toISOString().slice(0, 10)
}

const formatTaskRange = (task: UsageExportTask): string => {
  const tz = task.timezone || props.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  const startRaw = task.filters?.start_time ? new Date(task.filters.start_time) : null
  const endRaw = task.filters?.end_time ? new Date(new Date(task.filters.end_time).getTime() - 1000) : null
  const start = startRaw ? formatDateInTimezone(startRaw, tz) : ''
  const end = endRaw ? formatDateInTimezone(endRaw, tz) : ''
  return start && end ? `${start} ~ ${end}` : '-'
}

const formatTaskScopeSummary = (task: UsageExportTask): string => {
  const f = task.filters
  if (!f) return ''
  const parts: string[] = []
  if (task.scope === 'admin' && f.user_id) parts.push(`${t('admin.usage.user')} #${f.user_id}`)
  if (f.api_key_id) parts.push(`${t('usage.apiKeyFilter')} #${f.api_key_id}`)
  if (f.group_id) parts.push(`${t('admin.usage.group')} #${f.group_id}`)
  if (f.model) parts.push(f.model)
  if (task.scope === 'admin' && f.account_id) parts.push(`${t('admin.usage.account')} #${f.account_id}`)
  if (task.scope === 'admin' && f.entitlement_id) parts.push(`${t('admin.usage.entitlementId')} #${f.entitlement_id}`)
  return parts.join(' · ')
}

const formatBytes = (bytes: number): string => {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

watch(
  () => props.show,
  (visible) => {
    dialogSessionSeq++
    if (visible) {
      syncFromProps()
      tasksPage.value = 1
      void loadTasks()
    } else {
      requestSeq++
      tasksLoading.value = false
      loadError.value = ''
      stopPolling()
      pendingAutoDownloadTaskId.value = null
    }
  },
  { immediate: true }
)

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
})

onUnmounted(() => {
  isUnmounted = true
  dialogSessionSeq++
  requestSeq++
  pendingAutoDownloadTaskId.value = null
  document.removeEventListener('click', onDocumentClick)
  if (userSearchTimer) clearTimeout(userSearchTimer)
  if (apiKeySearchTimer) clearTimeout(apiKeySearchTimer)
  if (accountSearchTimer) clearTimeout(accountSearchTimer)
  stopPolling()
})
</script>
